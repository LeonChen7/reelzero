package feed

import (
	"context"
	"math"
	"sort"
	"time"

	"go_zero-tiktok/pkg/contract"
	"go_zero-tiktok/pkg/xerr"

	"github.com/zeromicro/go-zero/core/logx"
)

// RecommendConfig 推荐策略配置。
type RecommendConfig struct {
	// 召回倍数：每路召回 limit * FetchFactor 条没看过的候选
	FetchFactor int
	// 单作者每页最大重复次数
	MaxAuthorRepeat int
	// 曝光记录 TTL（由 FeedSeenRepo 使用）
	SeenTTL time.Duration
	// 曝光记录最大容量（由 FeedSeenRepo 使用）
	SeenMaxSize int
	// MaxScanPerSource 每一路召回最多往下翻多少条，找不够没看过的就停
	MaxScanPerSource int
	// 打分权重
	Weights ScorerWeights
	// HotScoreMid 热度分换算到 0~10000 时，换算成 5000 的那个热度分（见 hotTerm）
	HotScoreMid int64
}

// DefaultRecommendConfig 返回默认推荐配置。
func DefaultRecommendConfig() RecommendConfig {
	return RecommendConfig{
		FetchFactor:      3,
		MaxAuthorRepeat:  2,
		SeenTTL:          7 * 24 * time.Hour,
		SeenMaxSize:      5000,
		MaxScanPerSource: 300,
		Weights:          DefaultScorerWeights(),
		// 刚发布、还没有任何互动的视频：BaseScore 100 / (0+2)^1.5 ≈ 35，再乘 1000
		HotScoreMid: 35000,
	}
}

// recommendCandidate 是推荐策略内部候选。
type recommendCandidate struct {
	video    types.VideoBaseinfo
	popular  types.VideoPopular
	score    int64
	followed bool
	source   string // inbox / hot / global / mysql / replay
}

// RecommendStrategy 推荐策略：融合关注/热门/时间线三路召回，规则打分，去重打散。
type RecommendStrategy struct {
	videoRepo   domainVideoRepo
	popularRepo domainPopularRepo
	feedRepo    domainFeedRepo
	qosRepo     domainQoSRepo
	seenRepo    domainSeenRepo
	scorer      *Scorer
	config      RecommendConfig
	// timeline 未登录时的退路：没有曝光记录就没法去重，按时间线分页
	timeline *TimelineStrategy
}

// NewRecommendStrategy 创建推荐策略。
func NewRecommendStrategy(
	videoRepo domainVideoRepo,
	popularRepo domainPopularRepo,
	feedRepo domainFeedRepo,
	qosRepo domainQoSRepo,
	seenRepo domainSeenRepo,
	config RecommendConfig,
) *RecommendStrategy {
	def := DefaultRecommendConfig()
	if config.FetchFactor <= 0 {
		config.FetchFactor = def.FetchFactor
	}
	if config.MaxAuthorRepeat <= 0 {
		config.MaxAuthorRepeat = def.MaxAuthorRepeat
	}
	if config.SeenTTL <= 0 {
		config.SeenTTL = def.SeenTTL
	}
	if config.SeenMaxSize <= 0 {
		config.SeenMaxSize = def.SeenMaxSize
	}
	if config.MaxScanPerSource <= 0 {
		config.MaxScanPerSource = def.MaxScanPerSource
	}
	if config.HotScoreMid <= 0 {
		config.HotScoreMid = def.HotScoreMid
	}

	return &RecommendStrategy{
		videoRepo:   videoRepo,
		popularRepo: popularRepo,
		feedRepo:    feedRepo,
		qosRepo:     qosRepo,
		seenRepo:    seenRepo,
		scorer:      NewScorer(config.Weights),
		config:      config,
		timeline:    NewTimelineStrategy(videoRepo, popularRepo, feedRepo),
	}
}

// Name 返回策略名。
func (s *RecommendStrategy) Name() string {
	return "recommend"
}

// GetFeed 读取推荐 Feed 一页：从三路召回里找出这个用户**没看过**的视频，打分、打散，取前 limit 个。
//
// 翻页靠曝光记录而不是游标：每返回一页就把这些视频记为已曝光，下一页自然不会再出现。
// 不能按推荐分做游标：推荐分里有时效分、每次请求都在变，因为同作者打散而被跳过的高分视频
// 下一页会因为分数比游标高而被永远过滤掉。
// 返回的 NextCursor 只是一个“这是续页”的标记，内容不参与过滤。
func (s *RecommendStrategy) GetFeed(ctx context.Context, viewerID int64, cursor string, limit int32) (*Result, error) {
	if limit <= 0 || limit > 100 {
		return nil, xerr.NewInvalidParam("每页数量必须在1-100之间")
	}
	if _, err := DecodeRecommendCursor(cursor); err != nil {
		return nil, err
	}
	if viewerID <= 0 {
		return s.timeline.GetFeed(ctx, viewerID, cursor, limit)
	}
	continuation := cursor != ""

	// 1. 多源召回：每一路往下翻，直到凑够没看过的候选或者翻到上限
	want := int(limit) * s.config.FetchFactor
	if want < int(limit)*2 {
		want = int(limit) * 2
	}
	candidates, seenOnes, err := s.recall(ctx, viewerID, want)
	if err != nil {
		return nil, err
	}

	// 2. 打分、排序、同作者打散
	selected := s.rerank(s.rank(ctx, candidates), nil, limit)

	// 3. Redis 的几路都不够：从 MySQL 里按时间往前找没看过的
	if len(selected) < int(limit) {
		selected = s.fillFromMySQL(ctx, viewerID, selected, limit)
	}

	// 4. 全都看过了。首页不留空，把看过的按推荐分重新放一遍；续页就到此为止
	replayed := false
	if len(selected) == 0 && !continuation && len(seenOnes) > 0 {
		replay, err := s.hydrate(ctx, seenOnes)
		if err != nil {
			return nil, err
		}
		selected = s.rerank(s.rank(ctx, replay), nil, limit)
		replayed = true
	}

	// 5. 构造返回
	videos := make([]types.VideoBaseinfo, 0, len(selected))
	populars := make([]types.VideoPopular, 0, len(selected))
	seenVideoIDs := make([]int64, 0, len(selected))
	for _, c := range selected {
		videos = append(videos, c.video)
		populars = append(populars, c.popular)
		seenVideoIDs = append(seenVideoIDs, c.video.VideoID)
	}

	// 6. 写入曝光记录（失败不阻断主链路）
	if s.seenRepo != nil && len(seenVideoIDs) > 0 {
		if err := s.seenRepo.MarkSeen(ctx, viewerID, seenVideoIDs); err != nil {
			logx.Errorf("mark seen failed for user %d: %v", viewerID, err)
		}
	}

	var nextCursor string
	if len(selected) > 0 {
		last := selected[len(selected)-1]
		nextCursor = EncodeRecommendCursor(&RecommendCursor{Score: last.score, VideoID: last.video.VideoID})
	}

	return &Result{
		Videos:     videos,
		Populars:   populars,
		NextCursor: nextCursor,
		// 取满了才可能还有；重放看过的那一页之后不再继续
		HasMore: !replayed && len(selected) == int(limit),
		Total:   int64(len(videos)),
	}, nil
}

// recall 三路召回，返回没看过的候选，以及途中遇到的看过的索引（全都看过时用来重放）。
func (s *RecommendStrategy) recall(ctx context.Context, viewerID int64, want int) ([]recommendCandidate, []types.FeedIndex, error) {
	if s.feedRepo == nil {
		return nil, nil, nil
	}
	sources := []struct {
		name  string
		fetch func(beforeScore, beforeID int64, n int) ([]types.FeedIndex, error)
	}{
		{"inbox", func(bs, bid int64, n int) ([]types.FeedIndex, error) {
			return s.feedRepo.GetUserInbox(ctx, viewerID, bs, bid, n)
		}},
		{"hot", func(bs, bid int64, n int) ([]types.FeedIndex, error) {
			return s.feedRepo.GetHotVideosByCursor(ctx, bs, bid, n)
		}},
		{"global", func(bs, bid int64, n int) ([]types.FeedIndex, error) {
			return s.feedRepo.GetGlobalPool(ctx, bs, bid, n)
		}},
	}

	sourceOf := make(map[int64]string)
	var order []int64
	var seenOnes []types.FeedIndex
	seenSeen := make(map[int64]bool)
	for _, src := range sources {
		unseen, seen := s.scanUnseen(ctx, viewerID, src.name, src.fetch, want)
		for _, idx := range unseen {
			// 先出现的来源优先（inbox 最高），关注加权靠它判断
			if _, ok := sourceOf[idx.VideoID]; !ok {
				sourceOf[idx.VideoID] = src.name
				order = append(order, idx.VideoID)
			}
		}
		for _, idx := range seen {
			if !seenSeen[idx.VideoID] && len(seenOnes) < want {
				seenSeen[idx.VideoID] = true
				seenOnes = append(seenOnes, idx)
			}
		}
	}
	if len(order) == 0 {
		return nil, seenOnes, nil
	}

	videos, err := s.videoRepo.GetVideosByIDs(ctx, order)
	if err != nil {
		return nil, nil, err
	}
	candidates := make([]recommendCandidate, 0, len(videos))
	for _, v := range videos {
		candidates = append(candidates, recommendCandidate{video: v, source: sourceOf[v.VideoID]})
	}
	return candidates, seenOnes, nil
}

// scanUnseen 沿着一路召回往下翻，每一页用一次往返查出哪些看过，直到凑够 want 个没看过的、
// 这一路翻完，或者翻过 MaxScanPerSource 条。
//
// 只取每一路最前面的几十条是不够的：用户把它们看完，推荐就空了，哪怕库里还有几千个没看过的视频。
func (s *RecommendStrategy) scanUnseen(
	ctx context.Context,
	viewerID int64,
	name string,
	fetch func(beforeScore, beforeID int64, n int) ([]types.FeedIndex, error),
	want int,
) (unseen, seen []types.FeedIndex) {
	pageSize := max(want, 50)
	var beforeScore, beforeID int64
	for scanned := 0; scanned < s.config.MaxScanPerSource; {
		n := min(pageSize, s.config.MaxScanPerSource-scanned)
		page, err := fetch(beforeScore, beforeID, n)
		if err != nil {
			logx.Errorf("recommend recall %s failed: %v", name, err)
			return unseen, seen
		}
		if len(page) == 0 {
			return unseen, seen
		}
		scanned += len(page)

		ids := make([]int64, 0, len(page))
		for _, idx := range page {
			ids = append(ids, idx.VideoID)
		}
		seenSet := s.seenAmong(ctx, viewerID, ids)
		for _, idx := range page {
			if seenSet[idx.VideoID] {
				seen = append(seen, idx)
			} else {
				unseen = append(unseen, idx)
			}
		}
		if len(unseen) >= want || len(page) < n {
			return unseen, seen
		}
		last := page[len(page)-1]
		beforeScore, beforeID = last.Score, last.VideoID
	}
	return unseen, seen
}

// seenAmong 一次往返查出 ids 里看过的。Redis 出错时当作都没看过：宁可重复，不要空页。
func (s *RecommendStrategy) seenAmong(ctx context.Context, viewerID int64, ids []int64) map[int64]bool {
	if s.seenRepo == nil || viewerID <= 0 || len(ids) == 0 {
		return nil
	}
	seen, err := s.seenRepo.SeenAmong(ctx, viewerID, ids)
	if err != nil {
		logx.Errorf("check seen failed for user %d: %v", viewerID, err)
		return nil
	}
	return seen
}

// hydrate 把索引变成候选（重放看过的视频时用）。
func (s *RecommendStrategy) hydrate(ctx context.Context, indexes []types.FeedIndex) ([]recommendCandidate, error) {
	ids := make([]int64, 0, len(indexes))
	for _, idx := range indexes {
		ids = append(ids, idx.VideoID)
	}
	videos, err := s.videoRepo.GetVideosByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]recommendCandidate, 0, len(videos))
	for _, v := range videos {
		out = append(out, recommendCandidate{video: v, source: "replay"})
	}
	return out, nil
}

// rank 批量打分并按推荐分倒序排（同分按 video_id 降序，保证顺序稳定）。
func (s *RecommendStrategy) rank(ctx context.Context, candidates []recommendCandidate) []recommendCandidate {
	scored := s.score(ctx, candidates)
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		return scored[i].video.VideoID > scored[j].video.VideoID
	})
	return scored
}

// score 批量打分。
func (s *RecommendStrategy) score(ctx context.Context, candidates []recommendCandidate) []recommendCandidate {
	if len(candidates) == 0 {
		return nil
	}

	videoIDs := make([]int64, 0, len(candidates))
	for _, c := range candidates {
		videoIDs = append(videoIDs, c.video.VideoID)
	}

	// 批量查热度
	populars, err := s.popularRepo.GetPopularVideosByIDs(ctx, videoIDs)
	if err != nil {
		logx.Errorf("recommend score get populars failed: %v", err)
		populars = map[int64]types.VideoPopular{}
	}

	// 批量查热度分：它只在 Redis 的热门榜里，populars 来自 MySQL，里面的 HotScore 永远是 0
	hotScores := map[int64]int64{}
	if s.feedRepo != nil {
		if hs, err := s.feedRepo.GetHotScores(ctx, videoIDs); err != nil {
			logx.Errorf("recommend score get hot scores failed: %v", err)
		} else {
			hotScores = hs
		}
	}

	// 批量查 QoS
	var qosMetrics map[int64]types.VideoQoSMetrics
	if s.qosRepo != nil {
		qosMetrics, err = s.qosRepo.GetQoSMetricsByVideoIDs(ctx, videoIDs)
		if err != nil {
			logx.Errorf("recommend score get qos failed: %v", err)
			qosMetrics = map[int64]types.VideoQoSMetrics{}
		}
	}

	now := time.Now()
	result := make([]recommendCandidate, 0, len(candidates))
	for i := range candidates {
		c := &candidates[i]
		c.popular = populars[c.video.VideoID]
		c.popular.VideoID = c.video.VideoID
		c.popular.VideoQoSMetrics = qosMetrics[c.video.VideoID]
		c.popular.HotScore = hotScores[c.video.VideoID]
		// inbox 来源的视频作者视为已关注
		c.followed = c.source == "inbox"
		// 打分用换算到 0~10000 的热度；返回给前端的 c.popular 保留原始热度分
		ranked := c.popular
		ranked.HotScore = hotTerm(c.popular.HotScore, s.config.HotScoreMid)
		c.score = s.scorer.Score(c.video, ranked, c.followed, now)
		result = append(result, *c)
	}
	return result
}

// hotTerm 把热度分换算到和时效分同一个 0~10000 区间，加权求和时各项才可比。
//
// 热度分是 HN 公式的结果乘 1000，没有上界：刚发布的视频大约 35000，火起来能到几十万。
// 直接乘权重的话，它会把时效、关注、QoS 三项全部压住。这里用 x / (x + mid)：
// 热度分等于 mid 时得 5000，越热越接近 10000，单调、有上界；不在热门榜上（0）得 0。
func hotTerm(score, mid int64) int64 {
	if score <= 0 || mid <= 0 {
		return 0
	}
	x := float64(score)
	return int64(math.Round(10000 * x / (x + float64(mid))))
}

// rerank 同作者打散 + 截断。existing 是这一页已经选中的（补量时传入），它们也计入作者次数、不会重复选。
func (s *RecommendStrategy) rerank(scored []recommendCandidate, existing []recommendCandidate, limit int32) []recommendCandidate {
	selected := append(make([]recommendCandidate, 0, limit), existing...)
	picked := make(map[int64]bool, len(selected))
	authorCount := make(map[int64]int)
	for _, c := range selected {
		picked[c.video.VideoID] = true
		authorCount[c.video.AuthorID]++
	}

	for _, c := range scored {
		if len(selected) >= int(limit) {
			break
		}
		if picked[c.video.VideoID] || authorCount[c.video.AuthorID] >= s.config.MaxAuthorRepeat {
			continue
		}
		selected = append(selected, c)
		picked[c.video.VideoID] = true
		authorCount[c.video.AuthorID]++
	}
	return selected
}

// fillFromMySQL 三路 Redis 召回都不够时，从 MySQL 按发布时间往前找没看过的视频补量。
// 只取“最新的几个”没用：它们和全站候选池的头部是同一批，早就看过了。
func (s *RecommendStrategy) fillFromMySQL(ctx context.Context, viewerID int64, selected []recommendCandidate, limit int32) []recommendCandidate {
	var beforeMs, beforeID int64
	var unseen []recommendCandidate
	need := int(limit) - len(selected)
	for scanned := 0; scanned < s.config.MaxScanPerSource && len(unseen) < need*2; {
		batch := int32(min(max(need*2, 50), s.config.MaxScanPerSource-scanned))
		videos, err := s.videoRepo.GetVideosByCursor(ctx, beforeMs, beforeID, batch)
		if err != nil {
			logx.Errorf("recommend fill from mysql failed: %v", err)
			break
		}
		if len(videos) == 0 {
			break
		}
		scanned += len(videos)
		ids := make([]int64, 0, len(videos))
		for _, v := range videos {
			ids = append(ids, v.VideoID)
		}
		seen := s.seenAmong(ctx, viewerID, ids)
		for _, v := range videos {
			if !seen[v.VideoID] {
				unseen = append(unseen, recommendCandidate{video: v, source: "mysql"})
			}
		}
		if len(videos) < int(batch) {
			break
		}
		last := videos[len(videos)-1]
		beforeMs, beforeID = last.PublishedAtMs, last.VideoID
	}
	if len(unseen) == 0 {
		return selected
	}
	return s.rerank(s.rank(ctx, unseen), selected, limit)
}
