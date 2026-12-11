package video

import (
	"context"
	"time"

	"go_zero-tiktok/app/gateway/api/internal/svc"
	"go_zero-tiktok/app/gateway/api/internal/types"
	"go_zero-tiktok/app/gateway/api/internal/xray"
	interactionpb "go_zero-tiktok/app/interaction/rpc/interaction_pb"
	userpb "go_zero-tiktok/app/user/rpc/user_pb"
	videopb "go_zero-tiktok/app/video/rpc/video_pb"
	myutils "go_zero-tiktok/pkg/utils"
	"go_zero-tiktok/pkg/xerr"

	logger "go_zero-tiktok/pkg/logger"

	"github.com/zeromicro/go-zero/core/mr"
)

type GetFeedVideoLogic struct {
	*logger.ContextLogger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGetFeedVideoLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetFeedVideoLogic {
	return &GetFeedVideoLogic{
		ContextLogger: logger.WithContext(ctx),
		ctx:           ctx,
		svcCtx:        svcCtx,
	}
}

func (l *GetFeedVideoLogic) GetFeedVideo(req *types.FeedVideoRequest) (resp *types.FeedVideoResponse, err error) {
	// 从登录态取 viewer_id 透传给 video.rpc，合并 feed:global + feed:inbox:{uid}
	// 拿不到身份（未登录）时传 0，仅返回全站候选池
	viewerID, _ := myutils.GetUserIDFromContext(l.ctx)

	scene, limit := normalizeFeedParams(req)

	rpcResp, err := l.svcCtx.VideoRpc.GetFeedVideo(l.ctx, &videopb.GetFeedVideoRequest{
		Scene:    scene,
		Cursor:   req.Cursor,
		Limit:    limit,
		LastTime: req.LastTime,
		PageNum:  req.PageNum,
		PageSize: req.PageSize,
		ViewerId: viewerID,
	})
	if err != nil {
		return nil, xerr.HandleDaoError(err, "GetFeedVideo.GetFeedVideo")
	}

	// 互动计数和作者信息互不依赖，并行查：Feed 的耗时是 video + 两者中较慢的那个，而不是三段相加。
	// 两个都是失败降级：查不到就用空值，Feed 照常返回。
	var (
		interactionStats map[int64]*interactionpb.VideoInteractionStat
		authors          map[int64]types.UserBaseinfo
	)
	mr.FinishVoid(
		func() { interactionStats = l.batchGetInteractionStats(viewerID, rpcResp.Videos) },
		func() { authors = l.batchGetAuthors(rpcResp.Videos) },
	)

	items := make([]types.Item, 0, len(rpcResp.Videos))
	for _, v := range rpcResp.Videos {
		stat := interactionStats[v.VideoId]
		items = append(items, types.Item{
			Videos: types.VideoBaseinfo{
				VideoID:     v.VideoId,
				AuthorID:    v.AuthorId,
				VideoURL:    v.VideoUrl,
				CoverURL:    v.CoverUrl,
				Title:       v.Title,
				Description: v.Description,
				CreatedAt:   v.CreatedAt,
			},
			VideosPopular: types.VideoPopular{
				VideoID:       v.VideoId,
				VisitCount:    v.VisitCount,
				LikeCount:     stat.LikeCount,
				CommentCount:  stat.CommentCount,
				FavoriteCount: stat.FavoriteCount,
				HotScore:      v.HotScore,
			},
			Author:    authors[v.AuthorId],
			Liked:     stat.Liked,
			Favorited: stat.Favorited,
		})
	}

	return &types.FeedVideoResponse{
		Base:       types.BaseResponse{StatusCode: 0, StatusMsg: "ok"},
		Total:      rpcResp.Total,
		NextCursor: rpcResp.NextCursor,
		HasMore:    rpcResp.HasMore,
		Items:      items,
	}, nil
}

// enrichTimeout 补充信息（互动计数、作者）最多等多久，超时就降级。
const enrichTimeout = 500 * time.Millisecond

// normalizeFeedParams 将网关请求归一化为 scene/limit，cursor 由 video.rpc 内部处理。
func normalizeFeedParams(req *types.FeedVideoRequest) (scene string, limit int32) {
	scene = req.Scene
	if scene == "" {
		scene = "timeline"
	}

	limit = req.Limit
	if limit <= 0 {
		limit = req.PageSize
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	return
}

// batchGetAuthors 批量拉取作者基础信息，user rpc 失败时返回空对象。
func (l *GetFeedVideoLogic) batchGetAuthors(videos []*videopb.VideoInfo) map[int64]types.UserBaseinfo {
	result := make(map[int64]types.UserBaseinfo, len(videos))
	authorIDs := make([]int64, 0, len(videos))
	seen := make(map[int64]struct{}, len(videos))
	for _, v := range videos {
		if _, ok := seen[v.AuthorId]; ok {
			continue
		}
		seen[v.AuthorId] = struct{}{}
		authorIDs = append(authorIDs, v.AuthorId)
	}
	if len(authorIDs) == 0 {
		return result
	}

	// 从请求的 ctx 派生：保留 trace（这次调用挂在 Feed 请求的链路下面），客户端断开时一起取消。
	ctx, cancel := context.WithTimeout(l.ctx, enrichTimeout)
	defer cancel()

	rpcResp, err := l.svcCtx.UserRpc.BatchGetUserInfo(ctx, &userpb.BatchGetUserInfoRequest{
		UserIds: authorIDs,
	})
	if err != nil {
		// 降级在响应里看不出来（状态码 200、code 0，只是作者名是空的），压测和监控都会以为一切正常，
		// 所以要单独计数
		xray.FeedDegraded.Inc("user")
		l.Errorf("batch get authors failed: %v", err)
		return result
	}

	for _, u := range rpcResp.Users {
		if u == nil {
			continue
		}
		result[u.UserId] = types.UserBaseinfo{
			UserID:    u.UserId,
			Username:  u.Username,
			PhotoURL:  u.PhotoUrl,
			CreatedAt: u.CreatedAt,
			UpdatedAt: u.UpdatedAt,
		}
	}
	return result
}

// batchGetInteractionStats 批量拉取互动计数与当前用户状态，interaction 失败时返回默认值。
func (l *GetFeedVideoLogic) batchGetInteractionStats(viewerID int64, videos []*videopb.VideoInfo) map[int64]*interactionpb.VideoInteractionStat {
	result := make(map[int64]*interactionpb.VideoInteractionStat, len(videos))
	for _, v := range videos {
		result[v.VideoId] = &interactionpb.VideoInteractionStat{VideoId: v.VideoId}
	}
	if len(videos) == 0 {
		return result
	}

	videoIDs := make([]int64, 0, len(videos))
	for _, v := range videos {
		videoIDs = append(videoIDs, v.VideoId)
	}

	// 从请求的 ctx 派生：保留 trace（这次调用挂在 Feed 请求的链路下面），客户端断开时一起取消。
	ctx, cancel := context.WithTimeout(l.ctx, enrichTimeout)
	defer cancel()

	rpcResp, err := l.svcCtx.InteractionRpc.BatchGetVideoInteractionStats(ctx, &interactionpb.BatchGetVideoInteractionStatsRequest{
		VideoIds: videoIDs,
		UserId:   viewerID,
	})
	if err != nil {
		xray.FeedDegraded.Inc("interaction")
		l.Errorf("batch get interaction stats failed: %v", err)
		return result
	}

	for _, stat := range rpcResp.Stats {
		if stat != nil {
			result[stat.VideoId] = stat
		}
	}
	return result
}
