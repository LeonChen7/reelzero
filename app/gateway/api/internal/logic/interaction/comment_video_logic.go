package interaction

import (
	"context"
	"strings"

	"go_zero-tiktok/app/gateway/api/internal/logic/communication"
	"go_zero-tiktok/app/gateway/api/internal/svc"
	"go_zero-tiktok/app/gateway/api/internal/types"
	interactionpb "go_zero-tiktok/app/interaction/rpc/interaction_pb"
	myutils "go_zero-tiktok/pkg/utils"
	"go_zero-tiktok/pkg/xerr"

	logger "go_zero-tiktok/pkg/logger"
)

type CommentVideoLogic struct {
	*logger.ContextLogger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewCommentVideoLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CommentVideoLogic {
	return &CommentVideoLogic{
		ContextLogger: logger.WithContext(ctx),
		ctx:           ctx,
		svcCtx:        svcCtx,
	}
}

func (l *CommentVideoLogic) CommentVideo(req *types.CommentVideoRequest) (resp *types.CommentVideoResponse, err error) {
	userID, err := myutils.GetUserIDFromContext(l.ctx)
	if err != nil {
		return nil, xerr.NewUnauthorized("用户身份信息无效，请重新登录")
	}
	if req.VideoId == 0 {
		return nil, xerr.NewInvalidParam("视频ID不能为空")
	}
	commentText := strings.TrimSpace(req.CommentText)
	if commentText == "" {
		return nil, xerr.NewInvalidParam("评论内容不能为空")
	}

	rpcResp, err := l.svcCtx.InteractionRpc.CommentVideo(l.ctx, &interactionpb.CommentVideoRequest{
		UserId:      userID,
		VideoId:     req.VideoId,
		CommentText: commentText,
	})
	if err != nil {
		return nil, xerr.HandleDaoError(err, "CommentVideo.CreateComment")
	}

	// 评论成功后触发热度分重算（Kafka 事件解耦）。
	l.svcCtx.TriggerHotScoreRecalc(l.ctx, req.VideoId)

	// 评论通知交给后台任务（s07）。内容按字符截断，去重键用评论 ID：同一个人的每条评论各发一条通知
	communication.NotifyInteraction(l.ctx, l.svcCtx, communication.Notice{
		SenderID: userID, VideoID: req.VideoId, Type: "COMMENT",
		Title: "收到评论", Content: "有人评论了你的视频：" + communication.Excerpt(commentText, 50),
		EventID: communication.CommentEventID(rpcResp.CommentId),
	})

	return &types.CommentVideoResponse{
		Base:      types.BaseResponse{StatusCode: 0, StatusMsg: "评论发布成功"},
		CommentID: rpcResp.CommentId,
	}, nil
}
