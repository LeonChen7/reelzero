// Package dbx 统一创建 GORM 连接，并提供跨驱动的错误判断。
package dbx

import (
	"errors"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/zeromicro/go-zero/core/logx"
	mysqldriver "gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// PoolConf 连接池配置，yaml 里整段可以省略，零值会被换成下面的默认值。
//
// 预算：所有服务的 副本数 × MaxOpenConns 之和要小于 MySQL 的 max_connections（默认 151），
// 还要给迁移、运维连接留出余量。默认 4 个服务 × 1 副本 × 20 = 80。
type PoolConf struct {
	MaxOpenConns    int           `json:",optional"`
	MaxIdleConns    int           `json:",optional"`
	ConnMaxLifetime time.Duration `json:",optional"`
	ConnMaxIdleTime time.Duration `json:",optional"`
}

const (
	defaultMaxOpenConns    = 20
	defaultMaxIdleConns    = 10
	defaultConnMaxLifetime = 30 * time.Minute
	defaultConnMaxIdleTime = 5 * time.Minute
)

// WithDefaults 返回把零值替换成默认值之后的配置。
func (c PoolConf) WithDefaults() PoolConf {
	if c.MaxOpenConns <= 0 {
		c.MaxOpenConns = defaultMaxOpenConns
	}
	if c.MaxIdleConns <= 0 {
		c.MaxIdleConns = defaultMaxIdleConns
	}
	if c.MaxIdleConns > c.MaxOpenConns {
		c.MaxIdleConns = c.MaxOpenConns
	}
	if c.ConnMaxLifetime <= 0 {
		c.ConnMaxLifetime = defaultConnMaxLifetime
	}
	if c.ConnMaxIdleTime <= 0 {
		c.ConnMaxIdleTime = defaultConnMaxIdleTime
	}
	return c
}

// MustOpen 打开 MySQL 并配置连接池，失败直接退出进程（启动阶段）。
//
// 不能用 database/sql 的默认值：最大连接数不限、最多只保留 2 个空闲连接、连接永不过期。
// 并发一上来，每个请求都可能新建连接，用完又因为空闲池只有 2 个被关掉，
// 很快就撞上 MySQL 的 "Too many connections"。
func MustOpen(dsn string, pool PoolConf) *gorm.DB {
	db, err := gorm.Open(mysqldriver.Open(dsn), &gorm.Config{})
	logx.Must(err)
	logx.Must(db.Use(tracingPlugin{}))
	sqlDB, err := db.DB()
	logx.Must(err)

	p := pool.WithDefaults()
	sqlDB.SetMaxOpenConns(p.MaxOpenConns)
	sqlDB.SetMaxIdleConns(p.MaxIdleConns)
	sqlDB.SetConnMaxLifetime(p.ConnMaxLifetime)
	sqlDB.SetConnMaxIdleTime(p.ConnMaxIdleTime)
	watchPool(dbName(dsn), sqlDB)
	return db
}

// sqliteCoder 是 glebarez/go-sqlite 错误实现的接口，这里不 import 它，避免把 SQLite 驱动编进生产二进制。
// dbName 指标上用库名区分不同服务的连接池，解析不了就叫 unknown。
func dbName(dsn string) string {
	if cfg, err := mysql.ParseDSN(dsn); err == nil && cfg.DBName != "" {
		return cfg.DBName
	}
	return "unknown"
}

type sqliteCoder interface{ Code() int }

const (
	mysqlErrDupEntry       = 1062
	sqliteConstraintPK     = 1555 // SQLITE_CONSTRAINT_PRIMARYKEY
	sqliteConstraintUnique = 2067 // SQLITE_CONSTRAINT_UNIQUE
)

// IsDuplicateKey 判断是否撞了主键或唯一索引，MySQL 和测试用的 SQLite 都认。
//
// 没有用 gorm.Config{TranslateError: true}：打开它之后 GORM 会把 *mysql.MySQLError
// 整个替换成 gorm.ErrDuplicatedKey，项目里已有的 `errors.As(err, &mysqlErr) && Number == 1062`
// 幂等判断（interaction、communication）就全部失效了。
func IsDuplicateKey(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	var me *mysql.MySQLError
	if errors.As(err, &me) {
		return me.Number == mysqlErrDupEntry
	}
	var se sqliteCoder
	if errors.As(err, &se) {
		return se.Code() == sqliteConstraintUnique || se.Code() == sqliteConstraintPK
	}
	return false
}
