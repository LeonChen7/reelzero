package feed

import (
	"context"
	"fmt"
	"sort"
	"testing"

	"go_zero-tiktok/pkg/contract"
)

// 一个内存里的“视频库”：MySQL 有全部视频，Redis 的候选池只有最新的一部分。
type memFeed struct {
	videos  map[int64]types.VideoBaseinfo
	pool    []types.FeedIndex // feed:global
	inbox   []types.FeedIndex // feed:inbox:{viewer}
	deleted map[int64]bool    // MySQL 里已经查不到的视频
}

func newMemFeed(n int, poolSize int) *memFeed {
	m := &memFeed{videos: map[int64]types.VideoBaseinfo{}, deleted: map[int64]bool{}}
	base := int64(1796700000000)
	for i := int64(1); i <= int64(n); i++ {
		ms := base + (i/2)*1000 // 每两个视频同一时刻发布
		m.videos[i] = types.VideoBaseinfo{VideoID: i, PublishedAtMs: ms}
	}
	all := m.ordered()
	m.pool = all[:poolSize]
	return m
}

// ordered 全部视频按 (发布时间, id) 倒序
func (m *memFeed) ordered() []types.FeedIndex {
	var xs []types.FeedIndex
	for id, v := range m.videos {
		xs = append(xs, types.FeedIndex{VideoID: id, Score: v.PublishedAtMs})
	}
	sort.Slice(xs, func(i, j int) bool {
		if xs[i].Score != xs[j].Score {
			return xs[i].Score > xs[j].Score
		}
		return xs[i].VideoID > xs[j].VideoID
	})
	return xs
}

func before(xs []types.FeedIndex, ms, id int64, limit int) []types.FeedIndex {
	var out []types.FeedIndex
	for _, x := range xs {
		if (ms == 0 && id == 0) || x.Score < ms || (x.Score == ms && x.VideoID < id) {
			out = append(out, x)
			if len(out) == limit {
				break
			}
		}
	}
	return out
}

func (m *memFeed) GetVideosByIDs(_ context.Context, ids []int64) ([]types.VideoBaseinfo, error) {
	var out []types.VideoBaseinfo
	for _, id := range ids {
		if v, ok := m.videos[id]; ok && !m.deleted[id] {
			out = append(out, v)
		}
	}
	return out, nil
}

func (m *memFeed) GetVideosByCursor(_ context.Context, ms, id int64, limit int32) ([]types.VideoBaseinfo, error) {
	var out []types.VideoBaseinfo
	for _, x := range before(m.ordered(), ms, id, int(limit)) {
		out = append(out, m.videos[x.VideoID])
	}
	return out, nil
}

func (m *memFeed) GetPopularVideosByIDs(context.Context, []int64) (map[int64]types.VideoPopular, error) {
	return map[int64]types.VideoPopular{}, nil
}
func (m *memFeed) GetPopularVideosByCursor(context.Context, int64, int64, int32) ([]types.VideoPopular, error) {
	return nil, nil
}
func (m *memFeed) GetGlobalPool(_ context.Context, ms, id int64, limit int) ([]types.FeedIndex, error) {
	return before(m.pool, ms, id, limit), nil
}
func (m *memFeed) GetUserInbox(_ context.Context, _ int64, ms, id int64, limit int) ([]types.FeedIndex, error) {
	return before(m.inbox, ms, id, limit), nil
}
func (m *memFeed) GetHotVideosByCursor(context.Context, int64, int64, int) ([]types.FeedIndex, error) {
	return nil, nil
}
func (m *memFeed) GetHotScores(context.Context, []int64) (map[int64]int64, error) {
	return map[int64]int64{}, nil
}

func collect(t *testing.T, s Strategy, viewer int64, limit int32) []int64 {
	t.Helper()
	var got []int64
	cursor := ""
	for i := 0; i < 50; i++ {
		res, err := s.GetFeed(context.Background(), viewer, cursor, limit)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range res.Videos {
			got = append(got, v.VideoID)
		}
		if !res.HasMore {
			return got
		}
		if res.NextCursor == "" || res.NextCursor == cursor {
			t.Fatalf("has_more but the cursor did not move (page %d)", i+1)
		}
		cursor = res.NextCursor
	}
	t.Fatal("paging never ended")
	return nil
}

// 时间线先翻 Redis 候选池，翻完接着翻 MySQL，中间不重复、不遗漏。
func TestTimelineContinuesFromPoolIntoMySQL(t *testing.T) {
	m := newMemFeed(17, 7) // 17 个视频，候选池只有最新的 7 个
	s := NewTimelineStrategy(m, m, m)
	for _, limit := range []int32{1, 3, 4, 10} {
		got := collect(t, s, 0, limit)
		want := fmt.Sprint(idsOf(m.ordered()))
		if fmt.Sprint(got) != want {
			t.Fatalf("limit %d:\n got %v\nwant %s", limit, got, want)
		}
	}
}

// 关注流的游标取自索引，不是取自查出来的视频：最后一个视频被删了也不会卡住或重复。
func TestFollowingCursorComesFromIndex(t *testing.T) {
	m := newMemFeed(10, 10)
	m.inbox = m.ordered()
	m.deleted[m.inbox[2].VideoID] = true // 第一页的最后一条已经删了
	s := NewFollowingStrategy(m, m, m)

	got := collect(t, s, 42, 3)
	var want []int64
	for _, x := range m.inbox {
		if !m.deleted[x.VideoID] {
			want = append(want, x.VideoID)
		}
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("\n got %v\nwant %v", got, want)
	}
}

// 游标就是索引的 score，原样往返，和本机时区无关。
func TestTimelineCursorKeepsMilliseconds(t *testing.T) {
	m := newMemFeed(4, 4)
	m.videos[4] = types.VideoBaseinfo{VideoID: 4, PublishedAtMs: 1796700005999, CreatedAt: "2026-12-08 21:00:00"}
	m.pool = m.ordered()
	res, err := NewTimelineStrategy(m, m, m).GetFeed(context.Background(), 0, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	c, err := DecodeTimelineCursor(res.NextCursor)
	if err != nil {
		t.Fatal(err)
	}
	if c.PublishedAt != 1796700005999 || c.VideoID != 4 {
		t.Fatalf("cursor = %+v, want {1796700005999 4}", *c)
	}
}

func idsOf(xs []types.FeedIndex) []int64 {
	out := make([]int64, 0, len(xs))
	for _, x := range xs {
		out = append(out, x.VideoID)
	}
	return out
}
