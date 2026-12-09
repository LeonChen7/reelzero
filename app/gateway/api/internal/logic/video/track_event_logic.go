package video

import (
	"context"
	"fmt"

	"go_zero-tiktok/app/gateway/api/internal/svc"
	"go_zero-tiktok/app/gateway/api/internal/types"
	logger "go_zero-tiktok/pkg/logger"
	myutils "go_zero-tiktok/pkg/utils"
	"go_zero-tiktok/pkg/xerr"
)

type TrackEventLogic struct {
	*logger.ContextLogger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewTrackEventLogic(ctx context.Context, svcCtx *svc.ServiceContext) *TrackEventLogic {
	return &TrackEventLogic{
		ContextLogger: logger.WithContext(ctx),
		ctx:           ctx,
		svcCtx:        svcCtx,
	}
}

const maxTrackingEventsPerRequest = 100

func (l *TrackEventLogic) TrackEvent(req *types.TrackingEventsRequest) (resp *types.TrackingEventResponse, err error) {
	userID, _ := myutils.GetUserIDFromContext(l.ctx)
	// 一个请求最多带 100 个事件（s07）：客户端本来就按批上报，限制住单个请求能塞进 Kafka 的量
	if len(req.Events) > maxTrackingEventsPerRequest {
		return nil, xerr.NewInvalidParam(fmt.Sprintf("一次最多上报 %d 个埋点事件", maxTrackingEventsPerRequest))
	}

	if err := l.svcCtx.TrackingEventProducer.SendBatch(l.ctx, userID, req.Events); err != nil {
		l.Errorf("send tracking events failed: %v", err)
		// 埋点上报失败不阻断主链路，返回成功避免客户端重试风暴
	}

	return &types.TrackingEventResponse{
		Base: types.BaseResponse{StatusCode: 0, StatusMsg: "ok"},
	}, nil
}
