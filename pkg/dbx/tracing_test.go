package dbx

import (
	"context"
	"testing"

	"go_zero-tiktok/pkg/testutil"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestTracingPluginRecordsStatementsInsideTraces(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	defer otel.SetTracerProvider(prev)

	db := testutil.NewTestDB(t)
	if err := db.Use(tracingPlugin{}); err != nil {
		t.Fatal(err)
	}

	// No parent span: background work is not traced.
	var n int64
	if err := db.WithContext(context.Background()).Table("user_baseinfo").Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if got := len(rec.Ended()); got != 0 {
		t.Fatalf("expected no spans without a parent, got %d", got)
	}

	ctx, parent := tp.Tracer("test").Start(context.Background(), "request")
	if err := db.WithContext(ctx).Table("user_baseinfo").Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	parent.End()

	var dbSpan sdktrace.ReadOnlySpan
	for _, s := range rec.Ended() {
		if s.Name() == "mysql SELECT" {
			dbSpan = s
		}
	}
	if dbSpan == nil {
		t.Fatalf("no mysql SELECT span among %d spans", len(rec.Ended()))
	}
	if dbSpan.Parent().SpanID() != parent.SpanContext().SpanID() {
		t.Fatal("mysql span is not a child of the request span")
	}
	found := false
	for _, a := range dbSpan.Attributes() {
		if a.Key == "db.statement" && a.Value.AsString() != "" {
			found = true
		}
	}
	if !found {
		t.Fatal("db.statement attribute missing")
	}
}
