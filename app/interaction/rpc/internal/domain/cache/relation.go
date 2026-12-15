package cache

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	appLogger "go_zero-tiktok/pkg/logger"
	"go_zero-tiktok/pkg/xerr"

	"github.com/zeromicro/go-zero/core/stores/redis"
)

// Source 是 Redis 里的关系数据丢失后，用来重建的事实来源：MySQL。由 dal 的 VideoInteractionRepo 实现。
//
// MySQL 是事实来源，Redis 里的集合只是缓存，缺了就从这里重建。反过来不行：集合带 30 天 TTL，
// key 一过期（或者被淘汰、Redis 重启丢数据），拿 Redis 去覆盖 MySQL 会把历史点赞删光。
type Source interface {
	GetLikeUserIDsByVideoID(ctx context.Context, videoID int64) ([]int64, error)
	GetFavoriteUserIDsByVideoID(ctx context.Context, videoID int64) ([]int64, error)
	GetRecentLikedVideoIDs(ctx context.Context, userID int64, limit int) ([]int64, error)
	GetRecentFavoritedVideoIDs(ctx context.Context, userID int64, limit int) ([]int64, error)
}

// Relation 描述一种“用户—视频”关系（点赞或收藏）在 Redis 里用到的全部 key，以及重建时去 MySQL 查什么。
// 点赞和收藏的逻辑完全一样，共用一份。
type Relation struct {
	name             string
	usersKeyFmt      string
	userVideosKeyFmt string
	countKey         string
	dirtyKey         string
	opsKeyFmt        string
	inflightKeyFmt   string
	videoUsers       func(Source, context.Context, int64) ([]int64, error)
	userVideos       func(Source, context.Context, int64, int) ([]int64, error)
}

// Name 返回 "like" 或 "favorite"，用于日志和指标。
func (r Relation) Name() string { return r.name }

var (
	// Like 点赞关系。
	Like = Relation{
		name:             "like",
		usersKeyFmt:      VideoLikeUsersKey,
		userVideosKeyFmt: UserLikeVideosKey,
		countKey:         LikeCountKey,
		dirtyKey:         LikeDirtyKey,
		opsKeyFmt:        VideoLikeOpsKey,
		inflightKeyFmt:   VideoLikeInflightKey,
		videoUsers:       Source.GetLikeUserIDsByVideoID,
		userVideos:       Source.GetRecentLikedVideoIDs,
	}
	// Favorite 收藏关系。
	Favorite = Relation{
		name:             "favorite",
		usersKeyFmt:      VideoFavoriteUsersKey,
		userVideosKeyFmt: UserFavoriteVideosKey,
		countKey:         FavoriteCountKey,
		dirtyKey:         FavoriteDirtyKey,
		opsKeyFmt:        VideoFavoriteOpsKey,
		inflightKeyFmt:   VideoFavoriteInflightKey,
		videoUsers:       Source.GetFavoriteUserIDsByVideoID,
		userVideos:       Source.GetRecentFavoritedVideoIDs,
	}
)

// Lua 脚本的返回码
const (
	retNoop             = 0  // 已经是目标状态（重复点赞 / 本来就没赞）
	retChanged          = 1  // 状态改变了
	retUsersMissing     = -1 // 视频的关系集合不在 Redis 里，需要先从 MySQL 重建
	retUserListMissing  = -2 // 用户的列表不在 Redis 里，需要先从 MySQL 重建
	maxRebuildAttempts  = 3
	rebuildNotDoneError = "relation cache rebuild did not converge"
)

// addScript 建立关系：加入视频的用户集合、加入用户的视频列表、计数 +1、记录一条待落库变更、标记脏。
//
//	KEYS[1]=视频的用户集合 KEYS[2]=用户的视频列表 KEYS[3]=计数 hash KEYS[4]=脏集合 KEYS[5]=待落库变更
//	ARGV[1]=user_id ARGV[2]=score(毫秒) ARGV[3]=video_id ARGV[4]=TTL ARGV[5]/ARGV[6]=是否检查 KEYS[1]/KEYS[2] 存在
//
// 注意用户的视频列表里存的是 ARGV[3]（video_id），不是 user_id。
const addScript = `
if ARGV[5] == '1' and redis.call('EXISTS', KEYS[1]) == 0 then return -1 end
if ARGV[6] == '1' and redis.call('EXISTS', KEYS[2]) == 0 then return -2 end
if redis.call('SADD', KEYS[1], ARGV[1]) == 0 then return 0 end
redis.call('ZADD', KEYS[2], ARGV[2], ARGV[3])
if redis.call('HEXISTS', KEYS[3], ARGV[3]) == 1 then
	redis.call('HINCRBY', KEYS[3], ARGV[3], 1)
end
redis.call('HSET', KEYS[5], ARGV[1], '1')
redis.call('SADD', KEYS[4], ARGV[3])
redis.call('EXPIRE', KEYS[1], ARGV[4])
redis.call('EXPIRE', KEYS[2], ARGV[4])
redis.call('EXPIRE', KEYS[3], ARGV[4])
return 1
`

// removeScript 取消关系，参数同 addScript。
const removeScript = `
if ARGV[5] == '1' and redis.call('EXISTS', KEYS[1]) == 0 then return -1 end
if ARGV[6] == '1' and redis.call('EXISTS', KEYS[2]) == 0 then return -2 end
if redis.call('SREM', KEYS[1], ARGV[1]) == 0 then return 0 end
redis.call('ZREM', KEYS[2], ARGV[3])
if redis.call('HEXISTS', KEYS[3], ARGV[3]) == 1 then
	if redis.call('HINCRBY', KEYS[3], ARGV[3], -1) < 0 then
		redis.call('HSET', KEYS[3], ARGV[3], 0)
	end
end
redis.call('HSET', KEYS[5], ARGV[1], '0')
redis.call('SADD', KEYS[4], ARGV[3])
if redis.call('EXISTS', KEYS[1]) == 1 then redis.call('EXPIRE', KEYS[1], ARGV[4]) end
redis.call('EXPIRE', KEYS[2], ARGV[4])
redis.call('EXPIRE', KEYS[3], ARGV[4])
return 1
`

// loadUsersScript 用 MySQL 查出的用户重建视频的关系集合，再叠加还没落库的变更（先 inflight 后 ops，后者更新）。
// 集合已经存在就什么都不做：别的请求可能已经重建过、并且又改了它。
//
//	KEYS[1]=视频的用户集合 KEYS[2]=inflight KEYS[3]=ops  ARGV[1]=TTL ARGV[2..]=MySQL 里的 user_id
const loadUsersScript = `
if redis.call('EXISTS', KEYS[1]) == 1 then return 0 end
for i = 2, #ARGV, 5000 do
	redis.call('SADD', KEYS[1], unpack(ARGV, i, math.min(i + 4999, #ARGV)))
end
for _, k in ipairs({KEYS[2], KEYS[3]}) do
	local ops = redis.call('HGETALL', k)
	for j = 1, #ops, 2 do
		if ops[j + 1] == '1' then
			redis.call('SADD', KEYS[1], ops[j])
		else
			redis.call('SREM', KEYS[1], ops[j])
		end
	end
end
if redis.call('EXISTS', KEYS[1]) == 1 then redis.call('EXPIRE', KEYS[1], ARGV[1]) end
return 1
`

// loadUserListScript 用 MySQL 查出的最近 N 条重建用户的视频列表。
// score 用 N、N-1…1：顺序和 MySQL 一致，又都远小于实时写入时用的毫秒时间戳，所以新点赞永远排在前面。
//
//	KEYS[1]=用户的视频列表 ARGV[1]=TTL ARGV[2..]=video_id（新的在前）
const loadUserListScript = `
if redis.call('EXISTS', KEYS[1]) == 1 then return 0 end
local n = #ARGV - 1
for i = 2, #ARGV do
	redis.call('ZADD', KEYS[1], n - (i - 2), ARGV[i])
end
if n > 0 then redis.call('EXPIRE', KEYS[1], ARGV[1]) end
return 1
`

// isMemberScript 集合不在 Redis 里时返回 -1，由调用方重建后再查。
const isMemberScript = `
if redis.call('EXISTS', KEYS[1]) == 0 then return -1 end
return redis.call('SISMEMBER', KEYS[1], ARGV[1])
`

// takeOpsScript 把待落库变更整体改名成 inflight，返回 inflight 的全部内容（HGETALL 的扁平数组）。
// 上一轮的 inflight 还在（落库失败或进程崩溃），就先处理它，不拿新的。
const takeOpsScript = `
if redis.call('EXISTS', KEYS[2]) == 0 then
	if redis.call('EXISTS', KEYS[1]) == 0 then return {} end
	redis.call('RENAME', KEYS[1], KEYS[2])
end
return redis.call('HGETALL', KEYS[2])
`

// finishScript 落库成功后：删掉 inflight，计数缓存写成 MySQL 统计出的值；
// 期间没有新变更才清掉脏标记，否则留给下一轮。
//
//	KEYS[1]=inflight KEYS[2]=计数 hash KEYS[3]=脏集合 KEYS[4]=ops  ARGV[1]=video_id ARGV[2]=count ARGV[3]=TTL
const finishScript = `
redis.call('DEL', KEYS[1])
redis.call('HSET', KEYS[2], ARGV[1], ARGV[2])
redis.call('EXPIRE', KEYS[2], ARGV[3])
if redis.call('EXISTS', KEYS[4]) == 0 then
	redis.call('SREM', KEYS[3], ARGV[1])
end
return 1
`

func (c *LikeCountCache) relationKeys(rel Relation, userID, videoID int64) []string {
	return []string{
		fmtKey(rel.usersKeyFmt, videoID),
		fmtKey(rel.userVideosKeyFmt, userID),
		rel.countKey,
		rel.dirtyKey,
		fmtKey(rel.opsKeyFmt, videoID),
	}
}

// Apply 建立（add=true）或取消关系。返回 true 表示状态真的变了，false 表示本来就是目标状态。
// 关系集合或用户列表不在 Redis 里时，先从 MySQL 重建再重试；重建失败就报错，绝不在残缺的数据上继续写。
func (c *LikeCountCache) Apply(ctx context.Context, rel Relation, add bool, userID, videoID int64) (bool, error) {
	script := removeScript
	if add {
		script = addScript
	}
	keys := c.relationKeys(rel, userID, videoID)
	checkUsers, checkUserList := "1", "1"
	for i := 0; i < maxRebuildAttempts; i++ {
		ret, err := c.rdb.EvalCtx(ctx, script, keys,
			strconv.FormatInt(userID, 10), time.Now().UnixMilli(), strconv.FormatInt(videoID, 10),
			likeKeyTTLSeconds, checkUsers, checkUserList)
		if err != nil {
			return false, xerr.Wrap(err, fmt.Sprintf("LikeCountCache.Apply(%s)", rel.name))
		}
		code, _ := ret.(int64)
		switch code {
		case retChanged:
			return true, nil
		case retNoop:
			return false, nil
		case retUsersMissing:
			if err := c.loadVideoUsers(ctx, rel, videoID); err != nil {
				return false, err
			}
			checkUsers = "0"
		case retUserListMissing:
			if err := c.loadUserVideos(ctx, rel, userID); err != nil {
				return false, err
			}
			checkUserList = "0"
		default:
			return false, xerr.New(xerr.ServerBusy, fmt.Sprintf("LikeCountCache.Apply: unexpected script result %v", ret))
		}
	}
	return false, xerr.Wrap(fmt.Errorf("%s", rebuildNotDoneError), "LikeCountCache.Apply")
}

func (c *LikeCountCache) loadVideoUsers(ctx context.Context, rel Relation, videoID int64) error {
	if c.src == nil {
		return nil
	}
	return c.once(ctx, fmtKey(rel.usersKeyFmt, videoID), func(ctx context.Context) error {
		return c.doLoadVideoUsers(ctx, rel, videoID)
	})
}

// rebuildTimeout 一次重建最多等多久（从 MySQL 读 + 写回 Redis）。
const rebuildTimeout = 3 * time.Second

// once 同一个 key 同一时刻只重建一次，其他并发的调用等它完成、共享结果。
// 重建用的 ctx 不跟着第一个调用者取消：它代表所有在等的请求，第一个请求被客户端取消了，
// 不应该让其余几百个请求一起失败。超时单独给。
func (c *LikeCountCache) once(ctx context.Context, key string, fn func(context.Context) error) error {
	_, err := c.rebuild.Do(key, func() (any, error) {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rebuildTimeout)
		defer cancel()
		return nil, fn(rctx)
	})
	return err
}

func (c *LikeCountCache) doLoadVideoUsers(ctx context.Context, rel Relation, videoID int64) error {
	ids, err := rel.videoUsers(c.src, ctx, videoID)
	if err != nil {
		return xerr.Wrap(err, fmt.Sprintf("rebuild %s users of video %d", rel.name, videoID))
	}
	args := make([]any, 0, len(ids)+1)
	args = append(args, likeKeyTTLSeconds)
	for _, id := range ids {
		args = append(args, strconv.FormatInt(id, 10))
	}
	keys := []string{fmtKey(rel.usersKeyFmt, videoID), fmtKey(rel.inflightKeyFmt, videoID), fmtKey(rel.opsKeyFmt, videoID)}
	if _, err := c.rdb.EvalCtx(ctx, loadUsersScript, keys, args...); err != nil {
		return xerr.Wrap(err, fmt.Sprintf("rebuild %s users of video %d", rel.name, videoID))
	}
	appLogger.Infof("rebuilt %s users of video %d from MySQL: %d members", rel.name, videoID, len(ids))
	return nil
}

func (c *LikeCountCache) loadUserVideos(ctx context.Context, rel Relation, userID int64) error {
	if c.src == nil {
		return nil
	}
	return c.once(ctx, fmtKey(rel.userVideosKeyFmt, userID), func(ctx context.Context) error {
		return c.doLoadUserVideos(ctx, rel, userID)
	})
}

func (c *LikeCountCache) doLoadUserVideos(ctx context.Context, rel Relation, userID int64) error {
	ids, err := rel.userVideos(c.src, ctx, userID, userListCap)
	if err != nil {
		return xerr.Wrap(err, fmt.Sprintf("rebuild %s list of user %d", rel.name, userID))
	}
	args := make([]any, 0, len(ids)+1)
	args = append(args, likeKeyTTLSeconds)
	for _, id := range ids {
		args = append(args, strconv.FormatInt(id, 10))
	}
	if _, err := c.rdb.EvalCtx(ctx, loadUserListScript, []string{fmtKey(rel.userVideosKeyFmt, userID)}, args...); err != nil {
		return xerr.Wrap(err, fmt.Sprintf("rebuild %s list of user %d", rel.name, userID))
	}
	return nil
}

// IsMember 用户是否和视频有这种关系；集合不在 Redis 里时先从 MySQL 重建。
func (c *LikeCountCache) IsMember(ctx context.Context, rel Relation, userID, videoID int64) (bool, error) {
	key := fmtKey(rel.usersKeyFmt, videoID)
	member := strconv.FormatInt(userID, 10)
	ret, err := c.rdb.EvalCtx(ctx, isMemberScript, []string{key}, member)
	if err != nil {
		return false, xerr.Wrap(err, fmt.Sprintf("LikeCountCache.IsMember(%s)", rel.name))
	}
	if code, _ := ret.(int64); code != retUsersMissing {
		return code == 1, nil
	}
	if err := c.loadVideoUsers(ctx, rel, videoID); err != nil {
		return false, err
	}
	ok, err := c.rdb.SismemberCtx(ctx, key, member)
	if err != nil {
		return false, xerr.Wrap(err, fmt.Sprintf("LikeCountCache.IsMember(%s)", rel.name))
	}
	return ok, nil
}

// IsMembers IsMember 的批量版：一个 pipeline 查完所有视频，只有一次往返。
// Feed 每一页都要查每个视频“点没点赞”“收没收藏”，逐个查的话一页 20 个视频就是 40 次 Redis 往返。
// 集合不在 Redis 里的少数视频，再逐个走 IsMember（重建 + 查询）。
func (c *LikeCountCache) IsMembers(ctx context.Context, rel Relation, userID int64, videoIDs []int64) (map[int64]bool, error) {
	result := make(map[int64]bool, len(videoIDs))
	if len(videoIDs) == 0 {
		return result, nil
	}
	member := strconv.FormatInt(userID, 10)
	cmds := make([]interface{ Result() (any, error) }, len(videoIDs))
	err := c.rdb.Pipelined(func(p redis.Pipeliner) error {
		for i, id := range videoIDs {
			cmds[i] = p.Eval(ctx, isMemberScript, []string{fmtKey(rel.usersKeyFmt, id)}, member)
		}
		return nil
	})
	if err != nil {
		return nil, xerr.Wrap(err, fmt.Sprintf("LikeCountCache.IsMembers(%s)", rel.name))
	}
	for i, id := range videoIDs {
		ret, err := cmds[i].Result()
		if err != nil {
			return nil, xerr.Wrap(err, fmt.Sprintf("LikeCountCache.IsMembers(%s)", rel.name))
		}
		if code, _ := ret.(int64); code != retUsersMissing {
			result[id] = code == 1
			continue
		}
		ok, err := c.IsMember(ctx, rel, userID, id)
		if err != nil {
			return nil, err
		}
		result[id] = ok
	}
	return result, nil
}

// UserVideoIDs 分页获取用户点赞/收藏的视频 ID（按时间倒序）；列表不在 Redis 里时先从 MySQL 重建最近的 1000 条。
func (c *LikeCountCache) UserVideoIDs(ctx context.Context, rel Relation, userID int64, pageNum, pageSize int32) ([]int64, int64, error) {
	if pageNum <= 0 {
		pageNum = 1
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}

	key := fmtKey(rel.userVideosKeyFmt, userID)
	exists, err := c.rdb.ExistsCtx(ctx, key)
	if err != nil {
		return nil, 0, xerr.Wrap(err, "LikeCountCache.UserVideoIDs.Exists")
	}
	if !exists {
		if err := c.loadUserVideos(ctx, rel, userID); err != nil {
			return nil, 0, err
		}
	}

	total, err := c.rdb.ZcardCtx(ctx, key)
	if err != nil {
		return nil, 0, xerr.Wrap(err, "LikeCountCache.UserVideoIDs.Zcard")
	}
	start := int64((pageNum - 1) * pageSize)
	members, err := c.rdb.ZrevrangeCtx(ctx, key, start, start+int64(pageSize)-1)
	if err != nil {
		return nil, 0, xerr.Wrap(err, "LikeCountCache.UserVideoIDs.Zrevrange")
	}
	return parseIDs(members, rel.name+" video_id"), int64(total), nil
}

// Counts 批量读计数缓存。返回命中的计数和未命中的视频 ID。
func (c *LikeCountCache) Counts(ctx context.Context, rel Relation, videoIDs []int64) (map[int64]int64, []int64, error) {
	if len(videoIDs) == 0 {
		return map[int64]int64{}, nil, nil
	}
	fields := make([]string, 0, len(videoIDs))
	for _, id := range videoIDs {
		fields = append(fields, strconv.FormatInt(id, 10))
	}
	values, err := c.rdb.HmgetCtx(ctx, rel.countKey, fields...)
	if err != nil {
		return nil, nil, xerr.Wrap(err, "LikeCountCache.Counts.Hmget")
	}
	cached := make(map[int64]int64, len(videoIDs))
	var missed []int64
	for i, id := range videoIDs {
		if i >= len(values) || values[i] == "" {
			missed = append(missed, id)
			continue
		}
		v, err := strconv.ParseInt(values[i], 10, 64)
		if err != nil {
			appLogger.Warnf("parse %s_count cache failed, video_id=%d value=%s: %v", rel.name, id, values[i], err)
			missed = append(missed, id)
			continue
		}
		cached[id] = v
	}
	return cached, missed, nil
}

// SetCounts 回源后把 MySQL 的计数填进缓存，只填缓存里还没有的视频。
// 回源读 MySQL 和写缓存之间，syncer 可能已经落库并写入了更新的值（FinishSync）；
// 这里要是直接覆盖，旧值会一直留到下一次有人点赞，所以用 HSETNX，已有的值以缓存为准。
func (c *LikeCountCache) SetCounts(ctx context.Context, rel Relation, counts map[int64]int64) error {
	if len(counts) == 0 {
		return nil
	}
	args := make([]any, 0, 2*len(counts)+1)
	args = append(args, likeKeyTTLSeconds)
	for id, count := range counts {
		args = append(args, strconv.FormatInt(id, 10), strconv.FormatInt(count, 10))
	}
	if _, err := c.rdb.EvalCtx(ctx, fillCountsScript, []string{rel.countKey}, args...); err != nil {
		return xerr.Wrap(err, "LikeCountCache.SetCounts")
	}
	return nil
}

// fillCountsScript KEYS[1]=计数 hash  ARGV[1]=TTL ARGV[2..]=video_id, count 成对
const fillCountsScript = `
for i = 2, #ARGV, 2 do
	redis.call('HSETNX', KEYS[1], ARGV[i], ARGV[i + 1])
end
redis.call('EXPIRE', KEYS[1], ARGV[1])
return 1
`

// MarkDirty 把视频加入脏集合，让 syncer 下一轮重新统计它的计数。
func (c *LikeCountCache) MarkDirty(ctx context.Context, rel Relation, videoID int64) error {
	if _, err := c.rdb.SaddCtx(ctx, rel.dirtyKey, strconv.FormatInt(videoID, 10)); err != nil {
		return xerr.Wrap(err, "LikeCountCache.MarkDirty")
	}
	return nil
}

// PeekDirtyVideos 随机取最多 batch 个脏视频，但不移除：处理成功之后由 FinishSync 移除。
// 不能取出来就 SREM：进程在落库前崩溃，这些视频的脏标记就丢了。
func (c *LikeCountCache) PeekDirtyVideos(ctx context.Context, rel Relation, batch int) ([]int64, error) {
	if batch <= 0 {
		batch = 100
	}
	members, err := c.rdb.SrandmemberCtx(ctx, rel.dirtyKey, batch)
	if err != nil {
		return nil, xerr.Wrap(err, "LikeCountCache.PeekDirtyVideos")
	}
	return parseIDs(members, rel.name+" dirty video_id"), nil
}

// DirtyCount 还有多少个视频等着落库。持续上涨说明 syncer 跟不上或者一直在失败。
func (c *LikeCountCache) DirtyCount(ctx context.Context, rel Relation) (int64, error) {
	n, err := c.rdb.ScardCtx(ctx, rel.dirtyKey)
	if err != nil {
		return 0, xerr.Wrap(err, "LikeCountCache.DirtyCount")
	}
	return n, nil
}

// TakePendingOps 取出一个视频待落库的变更：adds 是要插入 MySQL 的用户，removes 是要删除的。
// 变更被移到 inflight，在 FinishSync 之前一直保留；中途失败或崩溃，下一轮会再取到同一批。
func (c *LikeCountCache) TakePendingOps(ctx context.Context, rel Relation, videoID int64) (adds, removes []int64, err error) {
	keys := []string{fmtKey(rel.opsKeyFmt, videoID), fmtKey(rel.inflightKeyFmt, videoID)}
	ret, err := c.rdb.EvalCtx(ctx, takeOpsScript, keys)
	if err != nil {
		return nil, nil, xerr.Wrap(err, "LikeCountCache.TakePendingOps")
	}
	flat, _ := ret.([]any)
	for i := 0; i+1 < len(flat); i += 2 {
		uidStr, _ := flat[i].(string)
		op, _ := flat[i+1].(string)
		uid, err := strconv.ParseInt(uidStr, 10, 64)
		if err != nil {
			appLogger.Warnf("parse pending %s op user_id failed: %q", rel.name, uidStr)
			continue
		}
		if op == "1" {
			adds = append(adds, uid)
		} else {
			removes = append(removes, uid)
		}
	}
	return adds, removes, nil
}

// FinishSync 落库成功后调用：清掉 inflight，计数缓存对齐 MySQL；期间没有新变更才移除脏标记。
func (c *LikeCountCache) FinishSync(ctx context.Context, rel Relation, videoID, count int64) error {
	keys := []string{fmtKey(rel.inflightKeyFmt, videoID), rel.countKey, rel.dirtyKey, fmtKey(rel.opsKeyFmt, videoID)}
	if _, err := c.rdb.EvalCtx(ctx, finishScript, keys, strconv.FormatInt(videoID, 10), count, likeKeyTTLSeconds); err != nil {
		return xerr.Wrap(err, "LikeCountCache.FinishSync")
	}
	return nil
}

func parseIDs(members []string, what string) []int64 {
	ids := make([]int64, 0, len(members))
	for _, m := range members {
		id, err := strconv.ParseInt(strings.TrimSpace(m), 10, 64)
		if err != nil {
			appLogger.Warnf("parse %s failed: %q", what, m)
			continue
		}
		ids = append(ids, id)
	}
	return ids
}
