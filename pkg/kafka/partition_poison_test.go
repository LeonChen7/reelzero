package kafka

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// itemReader 按顺序吐出事件或解析错误，模拟 topic 里混进了一条不是合法 JSON 的消息。
type itemReader struct {
	mu        sync.Mutex
	items     []any // *Event 或 error
	committed []int64
}

func (r *itemReader) Fetch(ctx context.Context) (*Event, error) {
	r.mu.Lock()
	if len(r.items) > 0 {
		it := r.items[0]
		r.items = r.items[1:]
		r.mu.Unlock()
		if err, ok := it.(error); ok {
			return nil, err
		}
		return it.(*Event), nil
	}
	r.mu.Unlock()
	<-ctx.Done()
	return nil, ctx.Err()
}

func (r *itemReader) Commit(_ context.Context, msg *Message) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.committed = append(r.committed, msg.Offset)
	return nil
}

func (r *itemReader) lastCommitted() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.committed) == 0 {
		return -1
	}
	return r.committed[len(r.committed)-1]
}

// L-s07-poison：offset 3 是一条解析不了的消息。修复前它既不 init 也不 markDone，
// 连续前缀停在 2，之后 4..9 全部处理成功也提交不上去；进程重启会从 3 开始把它们全部重放一遍。
func TestPartition_PoisonMessageDoesNotStallCommits(t *testing.T) {
	const total = 10
	const poison = 3
	reader := &itemReader{}
	for i := 0; i < total; i++ {
		msg := &Message{Topic: "t", Partition: 0, Offset: int64(i), Key: []byte(fmt.Sprintf("k%d", i))}
		if i == poison {
			reader.items = append(reader.items, &DecodeError{Msg: msg, Err: errors.New("invalid character 'x'")})
			continue
		}
		reader.items = append(reader.items, &Event{Msg: msg})
	}

	var processed int32
	pool := NewWorkerPool(4, 16, ConsumerHandlerFunc(func(context.Context, *Event) error {
		atomic.AddInt32(&processed, 1)
		return nil
	}))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pool.Start(ctx)
	part := NewPartition(reader, pool)
	part.Start(ctx)

	ok := waitFor(2*time.Second, func() bool { return reader.lastCommitted() == total-1 })
	part.Stop()
	pool.StopAndWait()
	if !ok {
		t.Fatalf("processed %d messages but commits stopped at offset %d; want %d (the poison message must be skipped, not block the partition)",
			atomic.LoadInt32(&processed), reader.lastCommitted(), total-1)
	}
	if got := atomic.LoadInt32(&processed); got != total-1 {
		t.Fatalf("handler saw %d messages, want %d (everything except the poison one)", got, total-1)
	}
}

// DecodeError 要能被 errors.As 认出来，也要保留原始错误。
func TestDecodeErrorUnwraps(t *testing.T) {
	base := errors.New("unexpected end of JSON input")
	var err error = &DecodeError{Msg: &Message{Topic: "t", Partition: 1, Offset: 42}, Err: base}
	var de *DecodeError
	if !errors.As(err, &de) || de.Msg.Offset != 42 {
		t.Fatal("errors.As did not find the DecodeError")
	}
	if !errors.Is(err, base) {
		t.Fatal("DecodeError must unwrap to the JSON error")
	}
}
