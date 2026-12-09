package domain

import (
	"context"
	"testing"
	"time"

	feedpkg "go_zero-tiktok/app/video/rpc/internal/domain/feed"
	"go_zero-tiktok/pkg/contract"
	"go_zero-tiktok/pkg/event"
)

// 只实现用到的方法，其余来自嵌入的 nil 接口。
type hotVideos struct {
	IVideoRepo
	videos map[int64]types.VideoBaseinfo
}

func (h *hotVideos) GetVideosByIDs(_ context.Context, ids []int64) ([]types.VideoBaseinfo, error) {
	var out []types.VideoBaseinfo
	for _, id := range ids {
		if v, ok := h.videos[id]; ok {
			out = append(out, v)
		}
	}
	return out, nil
}

type popularStats struct {
	IPopularRepo
	stats  map[int64]types.VideoPopular
	visits map[int64]int64
}

func (p *popularStats) GetPopularVideosByIDs(_ context.Context, ids []int64) (map[int64]types.VideoPopular, error) {
	out := map[int64]types.VideoPopular{}
	for _, id := range ids {
		if s, ok := p.stats[id]; ok {
			out[id] = s
		}
	}
	return out, nil
}

func (p *popularStats) IncreaseVideoVisitCount(_ context.Context, id, delta int64) error {
	p.visits[id] += delta
	return nil
}

type hotBoard struct {
	IFeedRepo
	board []types.FeedIndex
	set   map[int64]int64
}

func (b *hotBoard) GetHotVideosByCursor(_ context.Context, _, _ int64, limit int) ([]types.FeedIndex, error) {
	return b.board[:min(limit, len(b.board))], nil
}

func (b *hotBoard) SetHotScores(_ context.Context, scores map[int64]int64) error {
	b.set = scores
	return nil
}

// L-s09-hot-stale：热度分要按“现在”重算。昨天的爆款没人再碰，分数应该掉到今天的新视频下面。
func TestRefreshHotScoresDecaysOldVideos(t *testing.T) {
	now := time.Now()
	calc := &feedpkg.HotScoreCalculator{BaseScore: 100, LikeWeight: 5, CommentWeight: 10, FavoriteWeight: 3, Gravity: 1.5}
	old := types.VideoPopular{VideoID: 1, VisitCount: 200, LikeCount: 50}
	fresh := types.VideoPopular{VideoID: 2, VisitCount: 20, LikeCount: 5}

	// 一小时时算的分数：旧视频当时很火
	staleOld := calc.Compute(old, now.Add(-time.Hour))
	freshScore := calc.Compute(fresh, now.Add(-30*time.Minute))
	if staleOld <= freshScore {
		t.Fatalf("setup: the old video should have been hotter an hour after publishing (%d vs %d)", staleOld, freshScore)
	}

	board := &hotBoard{board: []types.FeedIndex{{VideoID: 1, Score: staleOld}, {VideoID: 2, Score: freshScore}}}
	s := &VideoService{
		videoRepo: &hotVideos{videos: map[int64]types.VideoBaseinfo{
			1: {VideoID: 1, PublishedAtMs: now.Add(-30 * time.Hour).UnixMilli()}, // 实际已经发布 30 小时
			2: {VideoID: 2, PublishedAtMs: now.Add(-30 * time.Minute).UnixMilli()},
		}},
		popularRepo:        &popularStats{stats: map[int64]types.VideoPopular{1: old, 2: fresh}},
		feedRepo:           board,
		hotScoreCalculator: calc,
	}
	n, err := s.RefreshHotScores(context.Background(), 100)
	if err != nil || n != 2 {
		t.Fatalf("RefreshHotScores = %d, %v", n, err)
	}
	if board.set[1] >= board.set[2] {
		t.Fatalf("after refresh old=%d fresh=%d; the 30-hour-old video must have decayed below the new one", board.set[1], board.set[2])
	}
}

// L-s09-visits：真正开始播放才算一次访问。
func TestPlayEventCountsAVisit(t *testing.T) {
	stats := &popularStats{visits: map[int64]int64{}}
	h := NewTrackingEventHandler(nil, nil, &VideoService{popularRepo: stats})
	ev := event.PlayEvent{TrackingEventBase: event.TrackingEventBase{UserID: 1}, VideoID: 100}
	if err := h.Consume(context.Background(), ev.ToKafkaEvent("tracking-events")); err != nil {
		t.Fatal(err)
	}
	if stats.visits[100] != 1 {
		t.Fatalf("visits = %d, want 1", stats.visits[100])
	}
}
