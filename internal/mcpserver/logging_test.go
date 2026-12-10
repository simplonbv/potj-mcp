package mcpserver_test

import (
	"bytes"
	"encoding/json"
	"log"
	"log/slog"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"promptsonthejob.nl/mcp/internal/auth"
	"promptsonthejob.nl/mcp/internal/logging"
)

// captureLog makes slog's default logger log as in production, and returns a
// function to get the messages since the previous call.
func captureLog(t *testing.T) func() []map[string]any {
	t.Helper()
	// slog.SetDefault changes the log package too.
	logger, writer, flags := slog.Default(), log.Writer(), log.Flags()
	t.Cleanup(func() {
		slog.SetDefault(logger)
		log.SetOutput(writer)
		log.SetFlags(flags)
	})
	var output bytes.Buffer
	slog.SetDefault(slog.New(logging.NewHandler(slog.NewJSONHandler(&output, nil))))
	return func() []map[string]any {
		t.Helper()
		var messages []map[string]any
		for decoder := json.NewDecoder(&output); decoder.More(); {
			var message map[string]any
			require.NoError(t, decoder.Decode(&message))
			delete(message, "time")
			messages = append(messages, message)
		}
		return messages
	}
}

func TestHTTPLogging(t *testing.T) {
	messages := captureLog(t)
	h := newTestHTTP(t)
	handler := h.handler
	h.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = "10.0.0.1:1234"
		r.Header.Set("X-Forwarded-For", "203.0.113.1")
		r.Header.Set("User-Agent", "test/1")
		handler.ServeHTTP(w, r)
	})
	reader := h.token(t, auth.ScopePromptRead, "leiden")
	authenticated := map[string]any{
		"level": "INFO", "msg": "authenticated request", "sub": "user", "path": "/mcp",
		"ip": "203.0.113.1", "user_agent": "test/1", "organization": "leiden",
	}

	for _, version := range []string{legacyVersion, modernVersion} {
		for _, tool := range []string{"prompt_search", "prompt_get", "category_list", "tag_list", "unknown"} {
			h.post(t, version, reader, "tools/call",
				map[string]any{"name": tool, "arguments": map[string]any{"query": "geheim", "id": 1}})
			require.Equal(t, []map[string]any{authenticated, {
				"level": "INFO", "msg": "calling tool", "tool": tool,
				"ip": "203.0.113.1", "user_agent": "test/1", "organization": "leiden",
			}}, messages(), "%s %s", version, tool)
		}
		h.post(t, version, reader, "tools/list", nil)
		require.Equal(t, []map[string]any{authenticated}, messages())
	}

	h.post(t, modernVersion, h.token(t, auth.ScopePromptRead, nil), "tools/list", nil)
	refused := messages()
	require.Len(t, refused, 2)
	for _, message := range refused {
		require.Equal(t, "203.0.113.1", message["ip"])
		require.Equal(t, "test/1", message["user_agent"])
		require.NotContains(t, message, "organization")
	}
	require.Equal(t, "refusing token", refused[1]["msg"])
}
