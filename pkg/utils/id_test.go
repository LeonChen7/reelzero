package myutils

import (
	"testing"

	"github.com/bwmarrin/snowflake"
)

// 复现修复前的问题：两个副本都用节点 ID 1，交替生成时 ID 大量重复。
func TestSameNodeIDCollides(t *testing.T) {
	a, _ := snowflake.NewNode(1)
	b, _ := snowflake.NewNode(1)
	dup := 0
	for i := 0; i < 10000; i++ {
		if a.Generate() == b.Generate() {
			dup++
		}
	}
	if dup == 0 {
		t.Fatal("expected collisions between two nodes with the same ID")
	}
	t.Logf("两个节点 ID 都是 1：10000 次里有 %d 次生成了同一个 ID", dup)
}

func TestDifferentNodeIDsNeverCollide(t *testing.T) {
	a, _ := snowflake.NewNode(1)
	b, _ := snowflake.NewNode(2)
	seen := make(map[snowflake.ID]struct{}, 20000)
	for i := 0; i < 10000; i++ {
		for _, id := range []snowflake.ID{a.Generate(), b.Generate()} {
			if _, ok := seen[id]; ok {
				t.Fatalf("duplicate id %d", id)
			}
			seen[id] = struct{}{}
		}
	}
}

func TestResolveNodeID(t *testing.T) {
	tests := []struct {
		name       string
		env        string
		host       string
		pid        int
		wantID     int64
		wantSource string
		wantErr    bool
	}{
		{name: "env wins", env: "7", host: "h", pid: 1, wantID: 7, wantSource: "env"},
		{name: "env max", env: "1023", wantID: 1023, wantSource: "env"},
		{name: "env too large", env: "1024", wantErr: true},
		{name: "env negative", env: "-1", wantErr: true},
		{name: "env not a number", env: "pod-0", wantErr: true},
		{name: "hash fallback", host: "user-rpc-7d9f", pid: 1, wantID: 931, wantSource: "hash"},
		{name: "hash differs by pid", host: "user-rpc-7d9f", pid: 2, wantID: 310, wantSource: "hash"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id, src, err := resolveNodeID(tt.env, tt.host, tt.pid)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got id=%d", id)
				}
				return
			}
			if err != nil || id != tt.wantID || src != tt.wantSource {
				t.Fatalf("got (%d, %q, %v), want (%d, %q)", id, src, err, tt.wantID, tt.wantSource)
			}
		})
	}
}
