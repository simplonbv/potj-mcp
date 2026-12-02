package health_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"promptsonthejob.nl/mcp/internal/health"
)

type pinger struct{ err error }

func (p pinger) Ping(context.Context) error { return p.err }

func get(h http.Handler) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	h.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	return response
}

func TestLiveness(t *testing.T) {
	assert.Equal(t, http.StatusOK, get(health.Liveness()).Code)
}

func TestReadiness(t *testing.T) {
	assert.Equal(t, http.StatusOK, get(health.Readiness(slog.Default(), pinger{})).Code)
	assert.Equal(t, http.StatusServiceUnavailable,
		get(health.Readiness(slog.Default(), pinger{errors.New("down")})).Code)
}
