package metrics_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/metric"
	"promptsonthejob.nl/mcp/internal/metrics"
)

func TestHandler(t *testing.T) {
	provider, handler, err := metrics.New()
	require.NoError(t, err)
	histogram, err := provider.Meter("test").Float64Histogram("test.duration", metric.WithUnit("s"))
	require.NoError(t, err)
	histogram.Record(context.Background(), 1)

	res := httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	assert.Equal(t, http.StatusOK, res.Code)
	body := res.Body.String()
	for _, want := range []string{
		"go_goroutine_count ",
		"go_memory_used_bytes{",
		"go_schedule_duration_seconds_count ",
		"test_duration_seconds_count 1\n",
		`service_name="potj-mcp"`,
	} {
		assert.Contains(t, body, want)
	}
}
