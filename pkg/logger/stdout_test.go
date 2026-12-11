package logger

import (
	"bytes"
	"io"
	"strings"
	"sync"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

type bufSyncer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *bufSyncer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *bufSyncer) Sync() error { return nil }

// ERROR 也要出现在标准输出里：容器里（docker logs / kubectl logs）只看得到标准输出。
func TestErrorsReachStdout(t *testing.T) {
	buf := &bufSyncer{}
	old := stdout
	stdout = func() zapcore.WriteSyncer { return buf }
	defer func() { stdout = old }()

	l := zap.New(zapcore.NewTee(buildLogCores(io.Discard, io.Discard, zapcore.InfoLevel)...))
	l.Info("hello")
	l.Error("db down")
	out := buf.b.String()
	if !strings.Contains(out, "hello") || !strings.Contains(out, "db down") {
		t.Fatalf("stdout = %q", out)
	}
	l.Debug("noise")
	if strings.Contains(buf.b.String(), "noise") {
		t.Fatal("debug logged at info level")
	}
}
