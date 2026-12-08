package dbx

import (
	"errors"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	oteltrace "go.opentelemetry.io/otel/trace"
	"gorm.io/gorm"
)

const (
	spanKey      = "reelzero:span"
	maxStatement = 300
)

var tracer = otel.Tracer("go_zero-tiktok/pkg/dbx")

// tracingPlugin adds an OpenTelemetry span around every GORM statement that
// runs inside a traced request, so MySQL shows up as a hop in request traces.
// Statements with no parent span (background workers) are not traced.
type tracingPlugin struct{}

func (tracingPlugin) Name() string { return "reelzero:tracing" }

func (tracingPlugin) Initialize(db *gorm.DB) error {
	cb := db.Callback()
	hooks := []struct {
		op       string
		register func(name string, before bool, fn func(*gorm.DB)) error
	}{
		{"INSERT", func(n string, b bool, fn func(*gorm.DB)) error {
			if b {
				return cb.Create().Before("gorm:create").Register(n, fn)
			}
			return cb.Create().After("gorm:create").Register(n, fn)
		}},
		{"SELECT", func(n string, b bool, fn func(*gorm.DB)) error {
			if b {
				return cb.Query().Before("gorm:query").Register(n, fn)
			}
			return cb.Query().After("gorm:query").Register(n, fn)
		}},
		{"UPDATE", func(n string, b bool, fn func(*gorm.DB)) error {
			if b {
				return cb.Update().Before("gorm:update").Register(n, fn)
			}
			return cb.Update().After("gorm:update").Register(n, fn)
		}},
		{"DELETE", func(n string, b bool, fn func(*gorm.DB)) error {
			if b {
				return cb.Delete().Before("gorm:delete").Register(n, fn)
			}
			return cb.Delete().After("gorm:delete").Register(n, fn)
		}},
		{"ROW", func(n string, b bool, fn func(*gorm.DB)) error {
			if b {
				return cb.Row().Before("gorm:row").Register(n, fn)
			}
			return cb.Row().After("gorm:row").Register(n, fn)
		}},
		{"RAW", func(n string, b bool, fn func(*gorm.DB)) error {
			if b {
				return cb.Raw().Before("gorm:raw").Register(n, fn)
			}
			return cb.Raw().After("gorm:raw").Register(n, fn)
		}},
	}
	for _, h := range hooks {
		if err := h.register("reelzero:before_"+h.op, true, startSpan(h.op)); err != nil {
			return err
		}
		if err := h.register("reelzero:after_"+h.op, false, endDBSpan); err != nil {
			return err
		}
	}
	return nil
}

func startSpan(op string) func(*gorm.DB) {
	return func(db *gorm.DB) {
		ctx := db.Statement.Context
		if ctx == nil || !oteltrace.SpanContextFromContext(ctx).IsValid() {
			return
		}
		ctx, span := tracer.Start(ctx, "mysql "+op, oteltrace.WithSpanKind(oteltrace.SpanKindClient),
			oteltrace.WithAttributes(attribute.String("db.system", "mysql")))
		db.Statement.Context = ctx
		db.InstanceSet(spanKey, span)
	}
}

func endDBSpan(db *gorm.DB) {
	v, ok := db.InstanceGet(spanKey)
	if !ok {
		return
	}
	span, ok := v.(oteltrace.Span)
	if !ok {
		return
	}
	defer span.End()

	stmt := db.Statement.SQL.String()
	if len(stmt) > maxStatement {
		stmt = stmt[:maxStatement] + "…"
	}
	span.SetAttributes(
		attribute.String("db.statement", stmt),
		attribute.String("db.sql.table", db.Statement.Table),
		attribute.Int64("db.rows_affected", db.Statement.RowsAffected),
	)
	if db.Error != nil && !errors.Is(db.Error, gorm.ErrRecordNotFound) {
		span.RecordError(db.Error)
		span.SetStatus(codes.Error, db.Error.Error())
	}
}
