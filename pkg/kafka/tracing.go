package kafka

import (
	"context"

	"github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	oteltrace "go.opentelemetry.io/otel/trace"
)

var tracer = otel.Tracer("go_zero-tiktok/pkg/kafka")

// injectTraceHeaders writes the current trace context into Kafka headers.
func injectTraceHeaders(ctx context.Context) []kafka.Header {
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	headers := make([]kafka.Header, 0, len(carrier))
	for k, v := range carrier {
		headers = append(headers, kafka.Header{Key: k, Value: []byte(v)})
	}
	return headers
}

// extractTraceHeaders reads the trace context back out of Kafka headers.
func extractTraceHeaders(headers []kafka.Header) map[string]string {
	if len(headers) == 0 {
		return nil
	}
	m := make(map[string]string, len(headers))
	for _, h := range headers {
		m[h.Key] = string(h.Value)
	}
	return m
}

// startConsumeSpan continues the producer's trace, if the message carried one.
func startConsumeSpan(ctx context.Context, e *Event) (context.Context, oteltrace.Span) {
	topic := ""
	if e != nil && e.Msg != nil {
		topic = e.Msg.Topic
		if len(e.Msg.Trace) > 0 {
			ctx = otel.GetTextMapPropagator().Extract(ctx, propagation.MapCarrier(e.Msg.Trace))
		}
	}
	return tracer.Start(ctx, "kafka.consume "+topic,
		oteltrace.WithSpanKind(oteltrace.SpanKindConsumer),
		oteltrace.WithAttributes(attribute.String("messaging.system", "kafka"),
			attribute.String("messaging.source.name", topic)))
}

func endSpan(span oteltrace.Span, err error) {
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	span.End()
}
