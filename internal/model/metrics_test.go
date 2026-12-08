package model

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"promptsonthejob.nl/mcp/internal/metrics/metricstest"
)

func TestQueryTracer(t *testing.T) {
	recorded := metricstest.New(t)
	tracer := newQueryTracer()
	run := func(ctx context.Context, err error) {
		ctx = tracer.TraceQueryStart(ctx, nil, pgx.TraceQueryStartData{})
		tracer.TraceQueryEnd(ctx, nil, pgx.TraceQueryEndData{Err: err})
	}

	ctx := withQueryName(context.Background(), "get_prompt")
	run(ctx, nil)
	run(ctx, nil)
	run(ctx, &pgconn.PgError{Code: "42P01"})
	run(ctx, fmt.Errorf("slow: %w", context.DeadlineExceeded))
	run(ctx, errors.New("broken"))
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	run(canceled, canceled.Err())
	// Not one of our queries.
	run(context.Background(), nil)

	const query = "db.query.summary=get_prompt,db.system.name=postgresql"
	assert.Equal(t, map[string]int{
		query:                          2,
		query + ",error.type=42P01":    1,
		query + ",error.type=timeout":  1,
		query + ",error.type=canceled": 1,
		query + ",error.type=_OTHER":   1,
	}, recorded.Counts(t, "db.client.operation.duration"))
}
