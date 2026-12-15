package kafka

import (
	"time"

	"github.com/zeromicro/go-zero/core/metric"
)

var (
	consumerFailed = metric.NewCounterVec(&metric.CounterVecOpts{
		Namespace: "reelzero", Subsystem: "kafka", Name: "consumer_failed_total",
		Help:   "Messages that still failed after all retries, by where they went: fallback, dlq, dropped.",
		Labels: []string{"topic", "outcome"},
	})
	consumerLag = metric.NewGaugeVec(&metric.GaugeVecOpts{
		Namespace: "reelzero", Subsystem: "kafka", Name: "consumer_lag",
		Help:   "Messages in the partition not yet committed by this consumer group (high watermark - committed offset).",
		Labels: []string{"group", "topic", "partition"},
	})
	consumerLastCommit = metric.NewGaugeVec(&metric.GaugeVecOpts{
		Namespace: "reelzero", Subsystem: "kafka", Name: "consumer_last_commit_seconds",
		Help:   "Unix time of the last successful offset commit for the partition.",
		Labels: []string{"group", "topic", "partition"},
	})
)

// observeFailure 记录重试耗尽的消息去了哪里。测试里替换它来断言结果。
var observeFailure = func(topic, outcome string) {
	consumerFailed.Inc(topic, outcome)
}

// poolStopGrace StopAndWait 先等这么久让队列里的消息正常处理完，过了就取消正在处理的消息。
// 被取消的消息不提交 offset，重启后重投。go-zero 从收到 SIGTERM 到强杀只有 5.5 秒，见 periodic.DefaultStopGrace。
var poolStopGrace = 2 * time.Second
