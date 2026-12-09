package kafka

import (
	"context"
	"errors"
	"sync"
	"time"

	appLogger "go_zero-tiktok/pkg/logger"
)

// MessageReader 消息读取器接口，由 KafkaReader 实现
type MessageReader interface {
	Fetch(context.Context) (*Event, error)
	Commit(context.Context, *Message) error
}

// CloseableReader 可关闭的读取器（用于优雅关闭时解除 Fetch 阻塞）
type CloseableReader interface {
	Close() error
}

// commitCoordinator 保证同一 partition 的 offset 按"连续前缀"提交。
//
// 背景：分片并发处理会让同一 partition 各条消息的处理完成顺序乱序。若逐条直接提交，
// 高 offset 可能先于低 offset 提交，进程崩溃后低 offset 消息被 broker 认为已消费而被跳过（丢失）。
// 该协调器只提交"已成功处理的最长连续前缀"，保证 at-least-once 语义下不丢消息。
//
// 使用约定：fetcher 每 fetch 到一条消息必须先调用 init（按 offset 升序调用），
// 再提交给 pool；worker 处理成功后调用 markDone。init 先于同 partition 的任意 markDone。
type commitCoordinator struct {
	mu          sync.Mutex
	pending     map[int]map[int64]struct{} // partition -> 已处理但未达到提交条件的 offset
	base        map[int]int64              // partition -> 下一个应提交的 offset
	initialized map[int]bool               // partition -> base 是否已初始化

	// commitMu 让同一个 coordinator 的 Commit 串行执行；committed 记录已经成功提交到 broker 的最大 offset（s07）
	commitMu  sync.Mutex
	committed map[int]int64
}

func newCommitCoordinator() *commitCoordinator {
	return &commitCoordinator{
		pending:     make(map[int]map[int64]struct{}),
		base:        make(map[int]int64),
		initialized: make(map[int]bool),
		committed:   make(map[int]int64),
	}
}

// commitIfNewer 只在 to 比已提交的位置新时才调用 commit，并且一次只允许一个 commit 在执行（s07）。
//
// markDone 在锁里算出“可以提交到 to”，真正的 Commit 是一次网络调用，在锁外执行。修复前两个 worker 几乎同时完成时：
// A 算出 to=2、B 算出 to=3，B 的 Commit 先发出去，A 的后到，broker 上的位置从 3 退回 2。
// 进程这时候重启，offset 3 会被再处理一遍。修复后 A 发现 3 已经提交过，直接放弃。
func (c *commitCoordinator) commitIfNewer(partition int, to int64, commit func() error) error {
	c.commitMu.Lock()
	defer c.commitMu.Unlock()
	if last, ok := c.committed[partition]; ok && to <= last {
		return nil
	}
	if err := commit(); err != nil {
		return err
	}
	c.committed[partition] = to
	return nil
}

// init 初始化 partition 的起点 offset（首个被 fetch 到的 offset）。
// fetch 按 partition 内 offset 升序，因此首个 init 值即该 partition 的消费起点；
// 之后重复调用为 no-op。
func (c *commitCoordinator) init(partition int, offset int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.initialized[partition] {
		return
	}
	c.initialized[partition] = true
	c.base[partition] = offset
}

// markDone 记录 partition 的 offset 已处理成功。
// 若连续前缀推进，返回最高可提交的 offset 与 true；否则返回 false（等待前序补上）。
func (c *commitCoordinator) markDone(partition int, offset int64) (int64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.initialized[partition] {
		// 防御：理论上不会发生（fetcher 先 init 后 submit）。不提交，避免跳过前序。
		c.initialized[partition] = true
		c.base[partition] = offset
		return 0, false
	}

	base := c.base[partition]
	if offset < base {
		// 已提交过，忽略（rebalance 重投等场景）
		return 0, false
	}
	if offset != base {
		// 前序未处理完，先记入 pending 等待补齐
		if c.pending[partition] == nil {
			c.pending[partition] = make(map[int64]struct{})
		}
		c.pending[partition][offset] = struct{}{}
		return 0, false
	}

	// offset == base：连续，向前推进到第一个空洞
	next := offset + 1
	for {
		if _, ok := c.pending[partition][next]; ok {
			delete(c.pending[partition], next)
			next++
			continue
		}
		break
	}
	c.base[partition] = next
	return next - 1, true
}

type Partition struct {
	reader MessageReader
	pool   *WorkerPool

	stopOnce sync.Once
	stopCh   chan struct{}
}

func NewPartition(reader MessageReader, pool *WorkerPool) *Partition {
	return &Partition{reader: reader, pool: pool, stopCh: make(chan struct{})}
}

func (p *Partition) Start(ctx context.Context) {
	go func() {
		coord := newCommitCoordinator()
		for {
			select {
			case <-ctx.Done():
				return
			case <-p.stopCh:
				return
			default:
			}

			event, err := p.reader.Fetch(ctx)
			if err != nil {
				var bad *DecodeError
				if errors.As(err, &bad) {
					// 解析不了的消息（poison message）：记日志后跳过，但它的 offset 也必须算作“处理完”。
					// 修复前这里只打日志、sleep 2 秒，这个 offset 既不 init 也不 markDone，
					// 连续前缀在它这里断开：这个分区之后的消息全部处理成功，offset 却永远提交不上去（s07）。
					appLogger.Errorf("skip undecodable message: %v", bad)
					coord.init(bad.Msg.Partition, bad.Msg.Offset)
					p.commitFunc(ctx, coord, bad.Msg)()
					continue
				}
				if errors.Is(err, context.DeadlineExceeded) {
					continue
				}
				appLogger.Errorf("partition fetch failed: %v", err)
				select {
				case <-ctx.Done():
					return
				case <-p.stopCh:
					return
				case <-time.After(partitionFetchRetryWait):
				}
				continue
			}
			if event == nil || event.Msg == nil {
				continue
			}

			msg := event.Msg
			// 必须先于 submit：按 fetch 的 offset 升序初始化 partition 消费起点，
			// 保证并发处理下 commit 只推进"已处理的最长连续前缀"。
			coord.init(msg.Partition, msg.Offset)
			if err := p.pool.SubmitCtx(ctx, event, p.commitFunc(ctx, coord, msg)); err != nil {
				return
			}
		}
	}()
}

// commitFunc 生成该消息的提交回调：经 commitCoordinator 协调，只提交"连续前缀"。
// 同一 partition 前序消息未处理完时本次不提交，等待前序补齐后统一提交最高前缀。
func (p *Partition) commitFunc(ctx context.Context, coord *commitCoordinator, msg *Message) CommitFunc {
	return func() {
		if msg == nil || msg.Partition < 0 {
			return
		}
		to, ok := coord.markDone(msg.Partition, msg.Offset)
		if !ok {
			return
		}
		err := coord.commitIfNewer(msg.Partition, to, func() error {
			return p.reader.Commit(ctx, &Message{Topic: msg.Topic, Partition: msg.Partition, Offset: to})
		})
		if err != nil {
			appLogger.Errorf("commit message failed: partition=%d offset=%d err=%v", msg.Partition, to, err)
		}
	}
}

// Stop 停止 fetcher：不再从 broker 拉取新消息、不再向 pool 提交。
func (p *Partition) Stop() {
	p.stopOnce.Do(func() {
		close(p.stopCh)
	})
}

// Close 关闭底层 reader（可解除阻塞中的 Fetch）。
func (p *Partition) Close() error {
	if c, ok := p.reader.(CloseableReader); ok {
		return c.Close()
	}
	return nil
}
