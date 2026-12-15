package kafka

import (
	"strconv"
	"sync"
	"time"
)

// lagTracker 按分区算消费延迟：分区最新位置（high watermark）减去已提交的位置。
//
// 每次 fetch 都会带回分区的 high watermark，每次提交成功知道新的提交位置，两边都更新一次。
// 消费卡住、不再提交时，fetch 还在继续（直到队列满），延迟跟着分区增长；
// 连 fetch 都停了，延迟停在最后的值，last_commit_seconds 不再前进，告警看这两个一起。
type lagTracker struct {
	group string
	set   func(topic string, partition int, lag int64)

	mu      sync.Mutex
	hwm     map[lagKey]int64
	commits map[lagKey]int64
}

type lagKey struct {
	topic     string
	partition int
}

func newLagTracker(group string) *lagTracker {
	l := &lagTracker{group: group}
	l.set = func(topic string, partition int, lag int64) {
		consumerLag.Set(float64(lag), group, topic, strconv.Itoa(partition))
	}
	return l
}

// fetched 拿到一条消息。hwm 是分区里下一条要写入的 offset。
func (l *lagTracker) fetched(topic string, partition int, offset, hwm int64) {
	k := lagKey{topic, partition}
	l.mu.Lock()
	l.init()
	l.hwm[k] = hwm
	base, ok := l.commits[k]
	if !ok {
		base = offset - 1 // 还没提交过：至少 offset 之前的已经处理完了
	}
	lag := hwm - 1 - base
	l.mu.Unlock()
	l.set(topic, partition, max(lag, 0))
}

// committed 提交成功，offset 及之前的消息都处理完了。
func (l *lagTracker) committed(topic string, partition int, offset int64) {
	k := lagKey{topic, partition}
	l.mu.Lock()
	l.init()
	l.commits[k] = offset
	hwm, ok := l.hwm[k]
	l.mu.Unlock()
	if l.group != "" {
		consumerLastCommit.Set(float64(time.Now().Unix()), l.group, topic, strconv.Itoa(partition))
	}
	if ok {
		l.set(topic, partition, max(hwm-1-offset, 0))
	}
}

func (l *lagTracker) init() {
	if l.hwm == nil {
		l.hwm = make(map[lagKey]int64)
		l.commits = make(map[lagKey]int64)
	}
}
