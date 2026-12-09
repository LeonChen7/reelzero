package domain

import (
	"context"
	"time"

	feedpkg "go_zero-tiktok/app/video/rpc/internal/domain/feed"
	"go_zero-tiktok/pkg/contract"

	"github.com/zeromicro/go-zero/core/logx"
)

// VisitEventProducer 视频访问事件生产者接口，用于异步化访问量刷新。
type VisitEventProducer interface {
	Send(ctx context.Context, videoID int64, delta int64) error
	Close() error
}

// VideoService 视频领域服务，聚焦视频发布、Feed、搜索、热度排序等核心能力。
// 点赞/收藏等互动能力已拆分到 interaction 子领域。
type VideoService struct {
	videoRepo          IVideoRepo
	popularRepo        IPopularRepo
	qosRepo            IVideoQoSRepo
	storage            StorageProvider
	feedRepo           IFeedRepo
	hotScoreCalculator *feedpkg.HotScoreCalculator
	strategyFactory    *feedpkg.StrategyFactory
	visitProducer      VisitEventProducer
}

func NewVideoService(
	videoRepo IVideoRepo,
	popularRepo IPopularRepo,
	qosRepo IVideoQoSRepo,
	storage StorageProvider,
	feedRepo IFeedRepo,
	seenRepo ISeenRepo,
	hotScoreCalculator *feedpkg.HotScoreCalculator,
	visitProducer VisitEventProducer,
	recommendConfig feedpkg.RecommendConfig,
) *VideoService {
	return &VideoService{
		videoRepo:          videoRepo,
		popularRepo:        popularRepo,
		qosRepo:            qosRepo,
		storage:            storage,
		feedRepo:           feedRepo,
		visitProducer:      visitProducer,
		hotScoreCalculator: hotScoreCalculator,
		strategyFactory: feedpkg.NewStrategyFactory(
			feedpkg.NewTimelineStrategy(videoRepo, popularRepo, feedRepo),
			feedpkg.NewFollowingStrategy(videoRepo, popularRepo, feedRepo),
			feedpkg.NewHotStrategy(videoRepo, popularRepo, feedRepo),
			feedpkg.NewRecommendStrategy(videoRepo, popularRepo, feedRepo, qosRepo, seenRepo, recommendConfig),
		),
	}
}

// PublishVideo 创建视频并初始化 Popular 记录，发布成功后写入 Feed 候选池与热门榜。
// 候选池写入失败不阻断发布（DB 是主数据源，Redis 是加速层）。
// 返回发布时刻 publishAt，供 gateway 编排扇出时保证 feed:global 与 feed:inbox 的 score 一致。
func (s *VideoService) PublishVideo(ctx context.Context, videoID, authorID int64, videoObjectKey, coverObjectKey, title, description string) (time.Time, error) {
	// 截到毫秒：MySQL 的 datetime(3) 只存到毫秒（而且是四舍五入），Redis 索引的 score 也是毫秒。
	// 两边必须是同一个值，Feed 从 Redis 翻到 MySQL 兜底时才不会漏掉或重复边界上的视频（s08）。
	publishAt := time.Now().Truncate(time.Millisecond)
	if err := s.videoRepo.CreateVideoFromParams(ctx, videoID, authorID, videoObjectKey, coverObjectKey, title, description, publishAt); err != nil {
		return time.Time{}, err
	}
	if err := s.popularRepo.CreatePopularVideo(ctx, videoID); err != nil {
		return time.Time{}, err
	}

	// 写入候选池 feed:global（失败仅记日志，不影响发布主流程）
	if s.feedRepo != nil {
		if err := s.feedRepo.AddToGlobalPool(ctx, videoID, publishAt); err != nil {
			logx.Errorf("add video %d to feed global pool failed: %v", videoID, err)
		}
	}

	// 新视频发布后立即同步计算初始热度分并写入 hot:videos（Redis 写入失败不阻断发布）。
	if err := s.RecalculateHotScore(ctx, videoID); err != nil {
		logx.Errorf("recalculate hot score for new video %d failed: %v", videoID, err)
	}

	return publishAt, nil
}

// FanoutToUsers 关注流扇出：将视频写入每个粉丝的收件箱 feed:inbox:{uid}。
// 扇出属于"尽力而为"——失败仅记日志返回错误，由调用方决定是否阻断发布（设计上不应阻断）。
// 粉丝列表由 gateway 编排层从 communication.rpc 获取，本方法只写 video.rpc 自己的 Redis 索引。
func (s *VideoService) FanoutToUsers(ctx context.Context, videoID int64, userIDs []int64, publishAt time.Time) error {
	if s.feedRepo == nil || len(userIDs) == 0 {
		return nil
	}
	if err := s.feedRepo.FanoutInbox(ctx, videoID, userIDs, publishAt); err != nil {
		logx.Errorf("fanout video %d to %d users failed: %v", videoID, len(userIDs), err)
		return err
	}
	return nil
}

const (
	// followBackfill 关注一个人时，把他最近的多少条视频补进关注者的收件箱
	followBackfill = 20
	// unfollowScan 取关时检查对方最近的多少条视频。收件箱最多 500 条，更早的不可能还在里面
	unfollowScan = 500
)

// SyncFollowInbox 关注 / 取关之后修正关注者的收件箱（s08）。
//
// 推模式只在“发布那一刻”把视频推给当时的粉丝。所以修复前：新关注一个人，看不到他之前发的任何视频；
// 取关之后，他的视频还一直留在你的关注流里。关注时回填对方最近的 followBackfill 条，取关时把对方的视频删掉。
func (s *VideoService) SyncFollowInbox(ctx context.Context, userID, authorID int64, follow bool) error {
	if s.feedRepo == nil || userID <= 0 || authorID <= 0 || userID == authorID {
		return nil
	}
	limit := int32(followBackfill)
	if !follow {
		limit = unfollowScan
	}
	videos, _, err := s.videoRepo.GetVideosByAuthorID(ctx, authorID, 1, limit)
	if err != nil {
		return err
	}
	if follow {
		idx := make([]types.FeedIndex, 0, len(videos))
		for _, v := range videos {
			idx = append(idx, types.FeedIndex{VideoID: v.VideoID, Score: v.PublishedAtMs})
		}
		return s.feedRepo.AddToInbox(ctx, userID, idx)
	}
	ids := make([]int64, 0, len(videos))
	for _, v := range videos {
		ids = append(ids, v.VideoID)
	}
	return s.feedRepo.RemoveFromInbox(ctx, userID, ids)
}

// IncreaseVideoVisitCount 同步增加视频访问量，并触发热度分重算。
// 热度分写入 Redis 失败不阻断访问计数主流程。
func (s *VideoService) IncreaseVideoVisitCount(ctx context.Context, videoID int64, delta int64) error {
	if err := s.popularRepo.IncreaseVideoVisitCount(ctx, videoID, delta); err != nil {
		return err
	}
	if err := s.RecalculateHotScore(ctx, videoID); err != nil {
		logx.Errorf("recalculate hot score failed for video %d: %v", videoID, err)
	}
	return nil
}

// RecalculateHotScore 根据 MySQL 统计与发布时间重新计算并覆盖 Redis 热度分。
func (s *VideoService) RecalculateHotScore(ctx context.Context, videoID int64) error {
	if videoID == 0 || s.feedRepo == nil || s.hotScoreCalculator == nil {
		return nil
	}

	publishAt, err := s.videoRepo.GetVideoPublishAt(ctx, videoID)
	if err != nil {
		return err
	}

	populars, err := s.popularRepo.GetPopularVideosByIDs(ctx, []int64{videoID})
	if err != nil {
		return err
	}
	popular, ok := populars[videoID]
	if !ok {
		popular = types.VideoPopular{VideoID: videoID}
	}

	score := s.hotScoreCalculator.Compute(popular, publishAt)
	return s.feedRepo.RefreshHotScore(ctx, videoID, score, time.Now())
}

// RefreshHotScores 按当前时间重算热门榜前 limit 个视频的热度分（s09）。
//
// 热度公式里有“发布了多少小时”，分数本该随时间不断下降；但修复前只在点赞、播放这类事件发生时才重算，
// 一个昨天很火、今天没人碰的视频会一直保持昨天的高分，压在今天的新视频上面。由 HotScoreCleaner 定时调用。
// 返回重算了多少个。
func (s *VideoService) RefreshHotScores(ctx context.Context, limit int) (int, error) {
	if s.feedRepo == nil || s.hotScoreCalculator == nil || limit <= 0 {
		return 0, nil
	}
	indexes, err := s.feedRepo.GetHotVideosByCursor(ctx, 0, 0, limit)
	if err != nil || len(indexes) == 0 {
		return 0, err
	}
	// 分批：一次 IN 查询、一次 pipeline 不超过 hotRefreshBatch 个
	done := 0
	for start := 0; start < len(indexes); start += hotRefreshBatch {
		end := min(start+hotRefreshBatch, len(indexes))
		ids := make([]int64, 0, end-start)
		for _, idx := range indexes[start:end] {
			ids = append(ids, idx.VideoID)
		}
		videos, err := s.videoRepo.GetVideosByIDs(ctx, ids)
		if err != nil {
			return done, err
		}
		populars, err := s.popularRepo.GetPopularVideosByIDs(ctx, ids)
		if err != nil {
			return done, err
		}
		scores := make(map[int64]int64, len(videos))
		for _, v := range videos {
			p, ok := populars[v.VideoID]
			if !ok {
				p = types.VideoPopular{VideoID: v.VideoID}
			}
			scores[v.VideoID] = s.hotScoreCalculator.Compute(p, time.UnixMilli(v.PublishedAtMs))
		}
		if err := s.feedRepo.SetHotScores(ctx, scores); err != nil {
			return done, err
		}
		done += len(scores)
	}
	return done, nil
}

const hotRefreshBatch = 500

// RecordVisit 记录视频访问量与热度分。
// 若配置了访问事件生产者，则通过 Kafka 异步化（业务代码不创建 goroutine）；
// 否则同步执行 IncreaseVideoVisitCount 作为兜底。
func (s *VideoService) RecordVisit(ctx context.Context, videoID int64) {
	if videoID == 0 {
		return
	}
	if s.visitProducer != nil {
		if err := s.visitProducer.Send(ctx, videoID, 1); err != nil {
			logx.Errorf("send video visit event failed, video_id=%d: %v", videoID, err)
		}
		return
	}
	if err := s.IncreaseVideoVisitCount(ctx, videoID, 1); err != nil {
		logx.Errorf("record visit failed for video %d: %v", videoID, err)
	}
}

// GetVideosByIDs 根据视频 ID 列表批量查询视频信息。
func (s *VideoService) GetVideosByIDs(ctx context.Context, videoIDs []int64) ([]types.VideoBaseinfo, error) {
	return s.videoRepo.GetVideosByIDs(ctx, videoIDs)
}

// GetPopularVideos 获取热门视频列表（ID 水合为完整视频信息），并拼接 QoS 聚合指标。
func (s *VideoService) GetPopularVideos(ctx context.Context, pageNum, pageSize int32) ([]types.VideoBaseinfo, []types.VideoPopular, error) {
	videoPopulars, _, err := s.popularRepo.GetPopularVideoIDsByVisitCount(ctx, pageNum, pageSize)
	if err != nil {
		return nil, nil, err
	}

	videoIDs := make([]int64, 0, len(videoPopulars))
	for _, vp := range videoPopulars {
		videoIDs = append(videoIDs, vp.VideoID)
	}

	videos, err := s.videoRepo.GetVideosByIDs(ctx, videoIDs)
	if err != nil {
		return nil, nil, err
	}

	// 合并 QoS 指标（失败仅记日志，不影响 popular 主链路）。
	if s.qosRepo != nil {
		if err := s.mergeQoSMetrics(ctx, videoPopulars); err != nil {
			logx.Errorf("merge qos metrics failed: %v", err)
		}
	}

	return videos, videoPopulars, nil
}

// mergeQoSMetrics 把 video_qos_stat 指标合并到 VideoPopular 列表。
func (s *VideoService) mergeQoSMetrics(ctx context.Context, populars []types.VideoPopular) error {
	if len(populars) == 0 {
		return nil
	}
	videoIDs := make([]int64, 0, len(populars))
	for _, p := range populars {
		videoIDs = append(videoIDs, p.VideoID)
	}

	metrics, err := s.qosRepo.GetQoSMetricsByVideoIDs(ctx, videoIDs)
	if err != nil {
		return err
	}

	for i := range populars {
		populars[i].VideoQoSMetrics = metrics[populars[i].VideoID]
	}
	return nil
}

// SearchVideos 搜索视频。
// 访问量不在这里记：出现在搜索结果里不等于被看了，真正的播放由前端上报的 VideoPlay 埋点计数（s09）。
func (s *VideoService) SearchVideos(ctx context.Context, keyword string, pageNum, pageSize int32) ([]types.VideoBaseinfo, int64, error) {
	return s.videoRepo.SearchVideosByKeyword(ctx, keyword, pageNum, pageSize)
}

// GetVideosByAuthor 获取作者视频列表。访问量同样不在这里记（s09）。
func (s *VideoService) GetVideosByAuthor(ctx context.Context, authorID int64, pageNum, pageSize int32) ([]types.VideoBaseinfo, int64, error) {
	return s.videoRepo.GetVideosByAuthorID(ctx, authorID, pageNum, pageSize)
}

// GetFeedVideos 获取 Feed 流。viewerID 为当前浏览用户（<=0 表示无登录态，仅看全站候选池）。
// 根据 scene 路由到对应策略，默认 scene 为 timeline。
// 返回视频基础信息、热度统计、下一页游标、是否还有更多。
func (s *VideoService) GetFeedVideos(ctx context.Context, viewerID int64, scene, cursor string, limit int32) (*feedpkg.Result, error) {
	strategy, err := s.strategyFactory.Get(scene)
	if err != nil {
		return nil, err
	}

	// 修复前这里会给这一页的每个视频访问量 +1：视频只是出现在列表里，就算被“访问”了一次。
	// 访问量又是热度分的主要来源，于是越常被列出来的视频越热、越热越常被列出来（s09）。
	return strategy.GetFeed(ctx, viewerID, cursor, limit)
}
