// Package logging adds the details of the current request to log messages.
package logging

import (
	"context"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"

	"promptsonthejob.nl/mcp/internal/auth"
)

type requestKey struct{}

type request struct {
	ip        string
	userAgent string
}

// Middleware remembers the details of every request for NewHandler.
func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		details := request{ip: clientIP(r), userAgent: r.UserAgent()}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestKey{}, details)))
	})
}

type handler struct {
	slog.Handler
}

// NewHandler returns a handler that adds the IP address, user agent and
// organization of the current request to every message, as far as they are
// known. It finds them in the context, so log with slog's *Context functions.
func NewHandler(next slog.Handler) slog.Handler {
	return handler{next}
}

func (h handler) Handle(ctx context.Context, record slog.Record) error {
	record = record.Clone()
	if details, ok := ctx.Value(requestKey{}).(request); ok {
		record.AddAttrs(slog.String("ip", details.ip))
		if details.userAgent != "" {
			record.AddAttrs(slog.String("user_agent", details.userAgent))
		}
	}
	if organization := auth.OrganizationFromContext(ctx); organization != "" {
		record.AddAttrs(slog.String("organization", organization))
	}
	return h.Handler.Handle(ctx, record)
}

func (h handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return handler{h.Handler.WithAttrs(attrs)}
}

func (h handler) WithGroup(name string) slog.Handler {
	return handler{h.Handler.WithGroup(name)}
}

// clientIP returns the IP address of the client. Every proxy appends the
// address it got the request from to X-Forwarded-For, and a client can send
// that header too. So this follows it back from the last address, only as long
// as it finds internal addresses: those are our own proxies.
func clientIP(r *http.Request) string {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	ip := peer.Addr().Unmap()
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for len(hops) > 0 && isInternal(ip) {
		last := len(hops) - 1
		hop, err := netip.ParseAddr(strings.TrimSpace(hops[last]))
		if err != nil {
			break
		}
		ip, hops = hop.Unmap(), hops[:last]
	}
	return ip.String()
}

// sharedAddresses (RFC 6598) is where Scaleway's Kubernetes puts its pods.
var sharedAddresses = netip.MustParsePrefix("100.64.0.0/10")

func isInternal(ip netip.Addr) bool {
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || sharedAddresses.Contains(ip)
}
