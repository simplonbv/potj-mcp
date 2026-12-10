package logging_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"promptsonthejob.nl/mcp/internal/auth"
	"promptsonthejob.nl/mcp/internal/logging"
)

// logged returns the attributes of a message logged with ctx.
func logged(t *testing.T, ctx context.Context) map[string]any {
	t.Helper()
	var output bytes.Buffer
	logger := slog.New(logging.NewHandler(slog.NewJSONHandler(&output, nil)))
	logger.With("extra", true).InfoContext(ctx, "message")
	var message map[string]any
	require.NoError(t, json.Unmarshal(output.Bytes(), &message))
	assert.Equal(t, true, message["extra"])
	for _, key := range []string{"time", "level", "msg", "extra"} {
		delete(message, key)
	}
	return message
}

func loggedForRequest(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	var message map[string]any
	logging.Middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		message = logged(t, r.Context())
	})).ServeHTTP(httptest.NewRecorder(), r)
	return message
}

func TestHandler(t *testing.T) {
	assert.Empty(t, logged(t, context.Background()))

	// The stdio transport.
	ctx := auth.WithStdioOrganization(context.Background(), "leiden")
	assert.Equal(t, map[string]any{"organization": "leiden"}, logged(t, ctx))

	r := httptest.NewRequest(http.MethodGet, "/", nil)
	assert.Equal(t, map[string]any{"ip": "192.0.2.1"}, loggedForRequest(t, r))
	r.Header.Set("User-Agent", "test/1")
	assert.Equal(t, map[string]any{"ip": "192.0.2.1", "user_agent": "test/1"}, loggedForRequest(t, r))
}

func TestClientIP(t *testing.T) {
	for name, tc := range map[string]struct {
		peer      string
		forwarded []string
		want      string
	}{
		"direct":                {"203.0.113.1:1234", nil, "203.0.113.1"},
		"direct, IPv6":          {"[2001:db8::1]:1234", nil, "2001:db8::1"},
		"IPv4 in IPv6":          {"[::ffff:203.0.113.1]:1234", nil, "203.0.113.1"},
		"header without proxy":  {"203.0.113.1:1234", []string{"203.0.113.9"}, "203.0.113.1"},
		"proxy":                 {"10.0.0.1:1234", []string{"203.0.113.1"}, "203.0.113.1"},
		"proxy, IPv6":           {"[fd00::1]:1234", []string{"2001:db8::1"}, "2001:db8::1"},
		"proxy, Scaleway":       {"100.64.0.1:1234", []string{"203.0.113.1"}, "203.0.113.1"},
		"two proxies":           {"10.0.0.1:1234", []string{"203.0.113.1, 10.0.0.2"}, "203.0.113.1"},
		"two headers":           {"10.0.0.1:1234", []string{"203.0.113.1", "10.0.0.2"}, "203.0.113.1"},
		"made up by the client": {"10.0.0.1:1234", []string{"203.0.113.9, 203.0.113.1"}, "203.0.113.1"},
		"internal client":       {"10.0.0.1:1234", []string{"10.0.0.3, 10.0.0.2"}, "10.0.0.3"},
		"proxy without header":  {"10.0.0.1:1234", nil, "10.0.0.1"},
		"invalid header":        {"10.0.0.1:1234", []string{"unknown"}, "10.0.0.1"},
		"no IP address":         {"@", nil, "@"},
	} {
		t.Run(name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = tc.peer
			for _, value := range tc.forwarded {
				r.Header.Add("X-Forwarded-For", value)
			}
			assert.Equal(t, tc.want, loggedForRequest(t, r)["ip"])
		})
	}
}
