package domain

import (
	"context"
	"reflect"
	"testing"

	"go_zero-tiktok/pkg/contract"
)

// 只实现 SyncFollowInbox 用到的方法；其余方法来自嵌入的 nil 接口，被调到会 panic。
type authorVideos struct {
	IVideoRepo
	videos    []types.VideoBaseinfo
	lastLimit int32
}

func (a *authorVideos) GetVideosByAuthorID(_ context.Context, _ int64, _, pageSize int32) ([]types.VideoBaseinfo, int64, error) {
	a.lastLimit = pageSize
	n := int(pageSize)
	if n > len(a.videos) {
		n = len(a.videos)
	}
	return a.videos[:n], int64(len(a.videos)), nil
}

type inboxRecorder struct {
	IFeedRepo
	added   []types.FeedIndex
	removed []int64
}

func (r *inboxRecorder) AddToInbox(_ context.Context, _ int64, v []types.FeedIndex) error {
	r.added = v
	return nil
}
func (r *inboxRecorder) RemoveFromInbox(_ context.Context, _ int64, ids []int64) error {
	r.removed = ids
	return nil
}

// L-s08-follow-gap：关注时回填对方最近的视频（分数用毫秒发布时间），取关时删掉对方的视频。
func TestSyncFollowInbox(t *testing.T) {
	repo := &authorVideos{}
	for i := int64(30); i >= 1; i-- {
		repo.videos = append(repo.videos, types.VideoBaseinfo{VideoID: i, PublishedAtMs: 1796700000000 + i})
	}
	inbox := &inboxRecorder{}
	s := &VideoService{videoRepo: repo, feedRepo: inbox}
	ctx := context.Background()

	if err := s.SyncFollowInbox(ctx, 42, 7, true); err != nil {
		t.Fatal(err)
	}
	if len(inbox.added) != followBackfill || inbox.added[0] != (types.FeedIndex{VideoID: 30, Score: 1796700000030}) {
		t.Fatalf("backfill = %d items starting %v, want %d newest", len(inbox.added), inbox.added[0], followBackfill)
	}

	if err := s.SyncFollowInbox(ctx, 42, 7, false); err != nil {
		t.Fatal(err)
	}
	if repo.lastLimit != unfollowScan || len(inbox.removed) != 30 {
		t.Fatalf("unfollow scanned %d and removed %d, want scan %d and remove all 30", repo.lastLimit, len(inbox.removed), unfollowScan)
	}

	// 关注自己、或者参数不全，什么都不做
	inbox.added, inbox.removed = nil, nil
	_ = s.SyncFollowInbox(ctx, 7, 7, true)
	_ = s.SyncFollowInbox(ctx, 0, 7, false)
	if !reflect.DeepEqual(inbox, &inboxRecorder{}) {
		t.Fatal("self-follow or missing ids must not touch the inbox")
	}
}
