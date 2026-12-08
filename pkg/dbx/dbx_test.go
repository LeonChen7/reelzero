package dbx

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

type fakeSQLiteErr struct{ code int }

func (e *fakeSQLiteErr) Error() string { return fmt.Sprintf("sqlite error %d", e.code) }
func (e *fakeSQLiteErr) Code() int     { return e.code }

func TestIsDuplicateKey(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"gorm translated", gorm.ErrDuplicatedKey, true},
		{"mysql 1062", &mysql.MySQLError{Number: 1062, Message: "Duplicate entry 'alice-1' for key 'uk_username_status'"}, true},
		{"mysql 1062 wrapped", fmt.Errorf("create user: %w", &mysql.MySQLError{Number: 1062}), true},
		{"mysql other", &mysql.MySQLError{Number: 1205}, false},
		{"sqlite unique", &fakeSQLiteErr{code: 2067}, true},
		{"sqlite pk", &fakeSQLiteErr{code: 1555}, true},
		{"sqlite busy", &fakeSQLiteErr{code: 5}, false},
		{"plain", errors.New("boom"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsDuplicateKey(tt.err); got != tt.want {
				t.Fatalf("IsDuplicateKey(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

func TestPoolDefaults(t *testing.T) {
	got := PoolConf{}.WithDefaults()
	want := PoolConf{MaxOpenConns: 20, MaxIdleConns: 10, ConnMaxLifetime: 30 * time.Minute, ConnMaxIdleTime: 5 * time.Minute}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	// 空闲连接数不能超过最大连接数
	if c := (PoolConf{MaxOpenConns: 4, MaxIdleConns: 10}).WithDefaults(); c.MaxIdleConns != 4 {
		t.Fatalf("MaxIdleConns = %d, want 4", c.MaxIdleConns)
	}
}
