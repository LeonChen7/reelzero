package kafka

import (
	"errors"
	"testing"
	"time"

	"github.com/segmentio/kafka-go"
)

// L-s07-completion：异步写的失败只能从 Completion 回调拿到。修复前没设 Completion，Errors() 永远是空的。
func TestProducerReportsAsyncFailures(t *testing.T) {
	p := NewProducerWithConfig(ProducerConfig{Brokers: []string{"127.0.0.1:1"}, Topic: "t", Async: true})
	if p.writer.Completion == nil {
		t.Fatal("async writer has no Completion callback; delivery errors are lost")
	}

	boom := errors.New("broker unreachable")
	p.writer.Completion([]kafka.Message{{}, {}}, boom)
	select {
	case err := <-p.Errors():
		if !errors.Is(err, boom) {
			t.Fatalf("got %v, want it to wrap %v", err, boom)
		}
	default:
		t.Fatal("the failure did not reach Errors()")
	}

	p.writer.Completion([]kafka.Message{{}}, nil)
	select {
	case err := <-p.Errors():
		t.Fatalf("a successful write reported %v", err)
	default:
	}
}

// Completion 在 kafka-go 自己的 goroutine 里执行，阻塞它会卡住这个分区的所有写入。
// 没人读 Errors() 时，通道满了必须丢弃而不是阻塞。
func TestProducerCompletionNeverBlocks(t *testing.T) {
	p := NewProducerWithConfig(ProducerConfig{Brokers: []string{"127.0.0.1:1"}, Topic: "t", Async: true})
	done := make(chan struct{})
	go func() {
		for i := 0; i < producerErrQueueSize*3; i++ {
			p.writer.Completion([]kafka.Message{{}}, errors.New("fail"))
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Completion blocked when nobody was reading Errors()")
	}
	if n := len(p.Errors()); n != producerErrQueueSize {
		t.Fatalf("buffered %d errors, want %d", n, producerErrQueueSize)
	}
}
