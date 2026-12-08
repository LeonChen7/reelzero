package kafka

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// A message produced inside a trace is consumed as part of the same trace.
func TestTraceContextTravelsThroughHeaders(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	prevTP, prevProp := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	defer func() { otel.SetTracerProvider(prevTP); otel.SetTextMapPropagator(prevProp) }()

	ctx, producer := tp.Tracer("test").Start(context.Background(), "like request")
	headers := injectTraceHeaders(ctx)
	producer.End()
	if len(headers) == 0 {
		t.Fatal("no trace headers injected")
	}

	e := &Event{Msg: &Message{Topic: "video-like-events", Trace: extractTraceHeaders(headers)}}
	_, consume := startConsumeSpan(context.Background(), e)
	endSpan(consume, nil)

	got := consume.SpanContext().TraceID()
	if got != producer.SpanContext().TraceID() {
		t.Fatalf("consumer trace %s != producer trace %s", got, producer.SpanContext().TraceID())
	}
}

func TestConsumeWithoutHeadersStartsNewTrace(t *testing.T) {
	_, span := startConsumeSpan(context.Background(), &Event{Msg: &Message{Topic: "t"}})
	defer span.End()
	_ = span // must not panic on messages produced before tracing was added
}
