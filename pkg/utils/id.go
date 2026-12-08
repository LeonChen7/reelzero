package myutils

import (
	"context"
	"fmt"
	"hash/fnv"
	"log"
	"os"
	"strconv"

	"go_zero-tiktok/pkg/contract"
	"go_zero-tiktok/pkg/xerr"

	"github.com/bwmarrin/snowflake"
)

// snowflakeNode 全局雪花ID生成器实例
var snowflakeNode *snowflake.Node

func init() {
	// 修复前这里写死 snowflake.NewNode(1)：同一个服务起多个副本时，所有副本的节点 ID 都是 1，
	// 同一毫秒内各自从序号 0 开始递增，生成的 ID 一模一样，写库撞主键（s04 修复）。
	hostname, _ := os.Hostname()
	nodeID, source, err := resolveNodeID(os.Getenv(snowflakeNodeEnv), hostname, os.Getpid())
	if err != nil {
		panic(fmt.Sprintf("初始化雪花ID生成器失败: %v", err))
	}
	snowflakeNode, err = snowflake.NewNode(nodeID)
	if err != nil {
		panic(fmt.Sprintf("初始化雪花ID生成器失败: %v", err))
	}
	if source != "env" {
		log.Printf("[snowflake] 未设置 %s，节点 ID 由主机名和 PID 推导为 %d；多副本部署时请显式设置，避免冲突", snowflakeNodeEnv, nodeID)
	}
}

// snowflakeNodeEnv 雪花算法节点 ID 的环境变量，取值 0~1023，同一时刻运行的每个进程必须不同。
const snowflakeNodeEnv = "SNOWFLAKE_NODE_ID"

// resolveNodeID 优先使用环境变量；没设置时用 FNV 哈希把 主机名+PID 映射到 0~1023。
// 哈希只是兜底：N 个副本里至少两个撞号的概率约为 N(N-1)/2048，生产环境应该显式分配。
func resolveNodeID(env, hostname string, pid int) (int64, string, error) {
	maxNode := int64(-1 ^ (-1 << snowflake.NodeBits))
	if env != "" {
		id, err := strconv.ParseInt(env, 10, 64)
		if err != nil || id < 0 || id > maxNode {
			return 0, "", fmt.Errorf("%s=%q 不合法，应为 0~%d 的整数", snowflakeNodeEnv, env, maxNode)
		}
		return id, "env", nil
	}
	h := fnv.New32a()
	_, _ = fmt.Fprintf(h, "%s/%d", hostname, pid)
	return int64(h.Sum32()) % (maxNode + 1), "hash", nil
}

// GenerateUserID 生成用户ID
func GenerateUserID() int64 {
	return snowflakeNode.Generate().Int64()
}

// GenerateVideoID 生成视频ID
func GenerateVideoID() int64 {
	return snowflakeNode.Generate().Int64()
}

func GenerateCommentID() int64 {
	return snowflakeNode.Generate().Int64()
}

func GenerateRoomID() int64 {
	return snowflakeNode.Generate().Int64()
}

func GenerateMessageID() int64 {
	return snowflakeNode.Generate().Int64()
}

func GetUserIDFromContext(ctx context.Context) (int64, error) {
	if ctx == nil {
		return 0, xerr.New(500, "上下文为空")
	}

	if uid, ok := ctx.Value(types.ContextKeyUserID).(int64); ok && uid != 0 {
		return uid, nil
	}

	return 0, xerr.New(401, "用户未登录或登录已过期")
}
