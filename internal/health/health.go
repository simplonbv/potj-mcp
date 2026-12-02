// Package health provides the HTTP probe endpoints used by Kubernetes.
package health

import (
	"context"
	"log/slog"
	"net/http"
	"time"
)

// Pinger is the part of pgxpool.Pool the readiness check uses.
type Pinger interface {
	Ping(context.Context) error
}

// PingTimeout bounds the database ping of the readiness check.
const PingTimeout = 2 * time.Second

// Liveness answers 200 without touching the database.
func Liveness() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
}

// Readiness answers 200 when the database answers a ping, 503 otherwise.
func Readiness(logger *slog.Logger, db Pinger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), PingTimeout)
		defer cancel()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if err := db.Ping(ctx); err != nil {
			logger.WarnContext(ctx, "readiness check failed", "error", err)
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("database unavailable\n"))
			return
		}
		_, _ = w.Write([]byte("ok\n"))
	})
}
