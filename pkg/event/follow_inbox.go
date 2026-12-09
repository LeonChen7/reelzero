package event

import (
	"encoding/json"
	"fmt"

	"go_zero-tiktok/pkg/kafka"
)

const (
	// FollowInboxType 关注关系变化后修正收件箱的事件类型（s08）。
	FollowInboxType = "FollowInbox"
	// DefaultFollowInboxTopic 默认 topic。
	DefaultFollowInboxTopic = "video-follow-inbox"
)

func init() {
	kafka.RegisterEventFactory(FollowInboxType, func() any { return &FollowInboxEvent{} })
}

// FollowInboxEvent 用户 UserID 关注（Follow=true）或取关了 AuthorID。
// 由 Gateway 在关注 / 取关成功后发送，video.rpc 消费：关注时把对方最近的视频补进收件箱，取关时删掉。
type FollowInboxEvent struct {
	UserID   int64 `json:"user_id"`
	AuthorID int64 `json:"author_id"`
	Follow   bool  `json:"follow"`
}

// ToKafkaEvent 将事件序列化为 kafka.Event。
// key 用关注者的 ID：同一个人的关注、取关进同一个分区、由同一个 worker 按顺序处理，
// “先关注再马上取关”不会被反过来执行。
func (e FollowInboxEvent) ToKafkaEvent(topic string) *kafka.Event {
	key := []byte(fmt.Sprintf("%d", e.UserID))
	payload, _ := json.Marshal(e)
	return &kafka.Event{
		Type: FollowInboxType,
		Msg: &kafka.Message{
			Topic: topic,
			Key:   key,
			Value: payload,
		},
		Data: e,
	}
}
