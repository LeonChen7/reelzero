package kafka

import "time"

const (
	producerWriteTimeout = 10 * time.Second
	producerReadTimeout  = 10 * time.Second
	producerBatchSize    = 10
	producerBatchBytes   = 1048576
	producerBatchTimeout = 100 * time.Millisecond

	readerMinBytes = 1
	readerMaxBytes = 10e6
	readerMaxWait  = 500 * time.Millisecond

	DefaultConsumerWorkerCount = 10
	DefaultConsumerQueueSize   = 1000

	partitionFetchRetryWait = 2 * time.Second
)

// DLQTopic 消费组的死信 topic 名。broker 开着自动建 topic，第一次写入时创建。
func DLQTopic(groupID string) string {
	return groupID + ".dlq"
}
