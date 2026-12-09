package communication

import (
	"context"
	"fmt"
	"time"

	"go_zero-tiktok/app/communication/rpc/communication_pb"
	"go_zero-tiktok/app/gateway/api/internal/svc"
	"go_zero-tiktok/app/video/rpc/video_pb"
	appLogger "go_zero-tiktok/pkg/logger"
)

// Notice 一条互动通知。同一个接收人、同一个 EventID 在 messages 表里只会有一条（唯一索引 uk_receiver_event）。
type Notice struct {
	SenderID int64
	VideoID  int64
	Type     string
	Title    string
	Content  string
	EventID  string
}

// 稳定的去重键（s07）。修复前 EventID 带毫秒时间戳，每次都不一样，去重形同虚设：
// 点赞、取消、再点赞，作者会收到两条“有人点赞了你的视频”。messages.event_id 是 varchar(64)，注意长度。
func LikeEventID(senderID, videoID int64) string { return fmt.Sprintf("LIKE:%d:%d", senderID, videoID) }
func FavoriteEventID(senderID, videoID int64) string {
	return fmt.Sprintf("FAVORITE:%d:%d", senderID, videoID)
}
func CommentEventID(commentID int64) string { return fmt.Sprintf("COMMENT:%d", commentID) }

// Excerpt 按字符（rune）截断，超出时加省略号。
// 修复前是 content[:50]，按字节截断：中文一个字 3 个字节，经常切在半个字中间，生成的字符串不是合法 UTF-8。
// proto3 的 string 字段要求合法 UTF-8，gRPC 客户端序列化请求时就会报错，这条评论通知根本发不出去（s07）。
func Excerpt(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

// NotifyInteraction 把通知交给网关的后台任务执行，立即返回（s07）。
// 修复前在请求里同步调 video.rpc 和 communication.rpc，用户要等两个 RPC 都结束才拿到点赞结果。
func NotifyInteraction(ctx context.Context, svcCtx *svc.ServiceContext, n Notice) {
	if n.SenderID == 0 || n.VideoID == 0 {
		return
	}
	svcCtx.Background.Submit(ctx, "notify:"+n.Type, func(ctx context.Context) {
		if err := CreateMessageForInteraction(ctx, svcCtx, n); err != nil {
			appLogger.Errorf("notify %s failed sender=%d video=%d: %v", n.Type, n.SenderID, n.VideoID, err)
		}
	})
}

// CreateMessageForInteraction 查视频作者作为接收人，写一条站内消息。在后台任务里执行。
func CreateMessageForInteraction(ctx context.Context, svcCtx *svc.ServiceContext, n Notice) error {
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	videoResp, err := svcCtx.VideoRpc.GetVideosByIDs(callCtx, &video_pb.GetVideosByIDsRequest{
		VideoIds: []int64{n.VideoID},
	})
	if err != nil {
		return fmt.Errorf("query video %d: %w", n.VideoID, err)
	}
	if len(videoResp.Videos) == 0 {
		appLogger.Warnf("CreateMessageForInteraction video not found video_id=%d", n.VideoID)
		return nil
	}
	receiverID := videoResp.Videos[0].AuthorId
	if receiverID == 0 || receiverID == n.SenderID {
		return nil
	}

	_, err = svcCtx.CommunicationRpc.CreateMessage(callCtx, &communication_pb.CreateMessageRequest{
		ReceiverId: receiverID,
		Type:       n.Type,
		Title:      n.Title,
		Content:    n.Content,
		EventId:    n.EventID,
		SenderId:   n.SenderID,
		TargetId:   n.VideoID,
		TargetType: "video",
	})
	if err != nil {
		return fmt.Errorf("create message for receiver %d: %w", receiverID, err)
	}
	return nil
}
