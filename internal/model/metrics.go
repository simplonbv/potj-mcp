package model

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
	"promptsonthejob.nl/mcp/internal/metrics"
)

type queryNameKey struct{}

// withQueryName sets the name under which the latency of a query is recorded.
// The SQL itself is no use for that: it differs per organization and search.
func withQueryName(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, queryNameKey{}, name)
}

type queryStartKey struct{}

// queryTracer records the latency of queries that have a name, from sending
// them until their rows are read. Waiting for a connection is not included.
type queryTracer struct {
	duration metric.Float64Histogram
}

func newQueryTracer() *queryTracer {
	return &queryTracer{metrics.NewDurationHistogram(
		"db.client.operation.duration", "Duration of database queries.",
		0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 5, 10)}
}

func (t *queryTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, queryStartKey{}, time.Now())
}

func (t *queryTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	name, named := ctx.Value(queryNameKey{}).(string)
	start, started := ctx.Value(queryStartKey{}).(time.Time)
	if !named || !started {
		return
	}
	attributes := []attribute.KeyValue{semconv.DBSystemNamePostgreSQL, semconv.DBQuerySummary(name)}
	if data.Err != nil {
		attributes = append(attributes, semconv.ErrorTypeKey.String(queryErrorType(data.Err)))
	}
	t.duration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(attributes...))
}

// queryErrorType returns the SQLSTATE of an error from the database.
func queryErrorType(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return metrics.ErrorType(err)
}
