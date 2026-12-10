package mcpserver_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v2/jwa"
	"github.com/lestrrat-go/jwx/v2/jwk"
	"github.com/lestrrat-go/jwx/v2/jwt"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
	"promptsonthejob.nl/mcp/internal/auth"
	"promptsonthejob.nl/mcp/internal/logging"
	"promptsonthejob.nl/mcp/internal/mcpserver"
	"promptsonthejob.nl/mcp/internal/model"
	"promptsonthejob.nl/mcp/internal/skills"
)

type promptRepository struct{}

func (promptRepository) SearchPrompts(context.Context, string, string, ...model.PromptFilter) ([]model.PromptEntry, int, bool, error) {
	return nil, 0, false, nil
}

func (promptRepository) GetPromptByID(_ context.Context, organization string, id int) (*model.Prompt, error) {
	return &model.Prompt{PromptEntry: model.PromptEntry{ID: id}, Organization: organization}, nil
}

func (promptRepository) ListCategories(context.Context, string) ([]model.Category, error) {
	return nil, nil
}

func (promptRepository) ListTags(context.Context, string) ([]model.Tag, error) {
	return nil, nil
}

const (
	legacyVersion = "2025-11-25"
	modernVersion = "2026-07-28"
	// With a trailing slash, which the links leave out.
	webURL = "https://www.example.com/"
)

// testHTTP is the HTTP handler as used in production, including the token check.
type testHTTP struct {
	handler    http.Handler
	issuer     string
	signingKey jwk.Key
}

func newTestHTTP(t *testing.T) *testHTTP {
	t.Helper()
	return newTestHTTPWithSkills(t, nil, 0)
}

func newTestHTTPWithSkills(t *testing.T, catalog []*skills.Skill, ttl time.Duration) *testHTTP {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	signingKey, err := jwk.FromRaw(priv)
	require.NoError(t, err)
	require.NoError(t, signingKey.Set(jwk.KeyIDKey, "test"))
	key, err := jwk.FromRaw(pub)
	require.NoError(t, err)
	require.NoError(t, key.Set(jwk.KeyIDKey, "test"))
	require.NoError(t, key.Set(jwk.AlgorithmKey, jwa.EdDSA))
	keys := jwk.NewSet()
	require.NoError(t, keys.AddKey(key))
	jwks, err := json.Marshal(keys)
	require.NoError(t, err)
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(jwks)
	}))
	t.Cleanup(issuer.Close)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	validator, err := auth.NewValidator(ctx, issuer.URL, issuer.URL, "gallery")
	require.NoError(t, err)
	server := mcpserver.NewMCPServer(slog.Default(), promptRepository{}, nil, webURL, catalog, ttl)
	return &testHTTP{
		handler: logging.Middleware(validator.Protect("https://example.com/.well-known/oauth-protected-resource",
			mcpserver.NewHTTPHandler(server))),
		issuer:     issuer.URL,
		signingKey: signingKey,
	}
}

func (h *testHTTP) token(t *testing.T, scope, organization any) string {
	t.Helper()
	builder := jwt.NewBuilder().Issuer(h.issuer).Audience([]string{"gallery"}).
		Subject("user").Expiration(time.Now().Add(time.Minute)).Claim("scope", scope)
	if organization != nil {
		builder = builder.Claim(auth.OrganizationClaim, organization)
	}
	claims, err := builder.Build()
	require.NoError(t, err)
	signed, err := jwt.Sign(claims, jwt.WithKey(jwa.EdDSA, h.signingKey))
	require.NoError(t, err)
	return string(signed)
}

// post sends a request the way a client with the given protocol version does.
func (h *testHTTP) post(t *testing.T, version, token, method string, params map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	params = maps.Clone(params)
	if params == nil {
		params = map[string]any{}
	}
	message := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
	if !strings.HasPrefix(method, "notifications/") {
		message["id"] = 1
	}
	if version == modernVersion {
		params["_meta"] = map[string]any{
			"io.modelcontextprotocol/protocolVersion":    version,
			"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "test", "version": "1"},
			"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		}
	}
	body, err := json.Marshal(message)
	require.NoError(t, err)
	// The timeout ends a response that stays open.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	request := httptest.NewRequestWithContext(ctx, http.MethodPost, "/mcp", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	request.Header.Set("Mcp-Protocol-Version", version)
	if version == modernVersion {
		request.Header.Set("Mcp-Method", method)
		if name, ok := params["name"].(string); ok {
			request.Header.Set("Mcp-Name", name)
		} else if uri, ok := params["uri"].(string); ok && method == "resources/read" {
			request.Header.Set("Mcp-Name", uri)
		}
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response := httptest.NewRecorder()
	h.handler.ServeHTTP(response, request)
	require.NoError(t, ctx.Err(), "%s did not finish", method)
	require.Empty(t, response.Header().Get("Mcp-Session-Id"))
	return response
}

func TestHTTPToolScopes(t *testing.T) {
	h := newTestHTTP(t)
	reader, noScope := h.token(t, auth.ScopePromptRead, "leiden"), h.token(t, "", "leiden")
	malformedScope := h.token(t, []string{"unrelated", auth.ScopePromptRead, "another"}, "leiden")

	for _, tc := range []struct {
		version     string
		first       string
		firstParams map[string]any
	}{
		{legacyVersion, "initialize", map[string]any{
			"protocolVersion": legacyVersion,
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "test", "version": "1"},
		}},
		{modernVersion, "server/discover", nil},
	} {
		t.Run(tc.version, func(t *testing.T) {
			require.Equal(t, http.StatusUnauthorized, h.post(t, tc.version, "", tc.first, tc.firstParams).Code)
			require.Equal(t, http.StatusUnauthorized, h.post(t, tc.version, "invalid", tc.first, tc.firstParams).Code)
			for _, organization := range []any{nil, "", []string{"leiden"}, map[string]any{"leiden": map[string]any{}}, "Leiden", "org; drop table"} {
				token := h.token(t, auth.ScopePromptRead, organization)
				require.Equal(t, http.StatusForbidden, h.post(t, tc.version, token, tc.first, tc.firstParams).Code,
					"organization %v", organization)
			}
			response := h.post(t, tc.version, reader, tc.first, tc.firstParams)
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			require.Contains(t, response.Body.String(), `"`+tc.version+`"`)
			require.Contains(t, response.Body.String(), `"capabilities":{"tools":{}}`)
			if tc.version == legacyVersion {
				require.Equal(t, http.StatusAccepted, h.post(t, tc.version, reader, "notifications/initialized", nil).Code)
			}
			response = h.post(t, tc.version, noScope, "tools/list", nil)
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			require.Contains(t, response.Body.String(), `"name":"prompt_get"`)

			for _, call := range []map[string]any{
				{"name": "prompt_search", "arguments": map[string]any{"query": "", "featured": false, "offset": 0, "batch_size": 10}},
				{"name": "prompt_search", "arguments": map[string]any{"query": "", "category": "reply", "tags": []string{"brief"}}},
				{"name": "prompt_search", "arguments": map[string]any{"query": "", "type": "user"}},
				{"name": "prompt_search", "arguments": map[string]any{"query": "", "type": "system"}},
				{"name": "prompt_get", "arguments": map[string]any{"id": 1}},
				{"name": "category_list"},
				{"name": "tag_list"},
			} {
				for _, denied := range []string{noScope, malformedScope} {
					response = h.post(t, tc.version, denied, "tools/call", call)
					require.Equal(t, http.StatusOK, response.Code, response.Body.String())
					require.Contains(t, response.Body.String(), `"isError":true`)
					require.Contains(t, response.Body.String(), "insufficient scope: prompt:read required")
				}
				response = h.post(t, tc.version, reader, "tools/call", call)
				require.Equal(t, http.StatusOK, response.Code, response.Body.String())
				require.Contains(t, response.Body.String(), `"structuredContent"`)
				require.NotContains(t, response.Body.String(), `"isError":true`)
			}
		})
	}
}

func TestPromptSearchType(t *testing.T) {
	h := newTestHTTP(t)
	reader := h.token(t, auth.ScopePromptRead, "leiden")
	response := h.post(t, modernVersion, reader, "tools/list", nil)
	require.Contains(t, response.Body.String(), `"default":"user","enum":["user","system"]`)
	for _, invalid := range []any{"", "other", "User", nil} {
		response = h.post(t, modernVersion, reader, "tools/call",
			map[string]any{"name": "prompt_search", "arguments": map[string]any{"query": "", "type": invalid}})
		require.Contains(t, response.Body.String(), `"isError":true`, "type %v", invalid)
	}
}

// Clients must not be able to keep a stream open: that delays a shutdown.
func TestHTTPNoOpenStreams(t *testing.T) {
	h := newTestHTTPWithSkills(t, testSkills(t), time.Hour)
	reader := h.token(t, auth.ScopePromptRead, "leiden")
	response := h.post(t, modernVersion, reader, "subscriptions/listen",
		map[string]any{"notifications": map[string]any{"toolsListChanged": true, "resourcesListChanged": true}})
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), `"result"`)

	request := httptest.NewRequest(http.MethodGet, "/mcp", nil)
	request.Header.Set("Accept", "text/event-stream")
	request.Header.Set("Authorization", "Bearer "+reader)
	response = httptest.NewRecorder()
	h.handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusMethodNotAllowed, response.Code)
}

type bearerTransport string

func (token bearerTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	request = request.Clone(request.Context())
	request.Header.Set("Authorization", "Bearer "+string(token))
	return http.DefaultTransport.RoundTrip(request)
}

func TestHTTPClient(t *testing.T) {
	h := newTestHTTP(t)
	httpServer := httptest.NewServer(h.handler)
	t.Cleanup(httpServer.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   httpServer.URL,
		HTTPClient: &http.Client{Transport: bearerTransport(h.token(t, auth.ScopePromptRead, "leiden"))},
	}, nil)
	require.NoError(t, err)
	defer func() { _ = session.Close() }()
	require.Equal(t, modernVersion, session.InitializeResult().ProtocolVersion)

	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "prompt_get", Arguments: map[string]any{"id": 1}})
	require.NoError(t, err)
	require.False(t, result.IsError)
}

func TestLocalToolScopes(t *testing.T) {
	for _, grant := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		serverCtx := ctx
		if grant {
			serverCtx = auth.WithStdioOrganization(auth.WithStdioScopes(ctx), "leiden")
		}
		server := mcpserver.NewMCPServer(slog.Default(), promptRepository{}, nil, webURL, nil, 0)
		serverTransport, clientTransport := mcp.NewInMemoryTransports()
		serverSession, err := server.Connect(serverCtx, serverTransport, nil)
		require.NoError(t, err)
		defer func() { _ = serverSession.Close() }()
		client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
		clientSession, err := client.Connect(ctx, clientTransport, nil)
		require.NoError(t, err)
		defer func() { _ = clientSession.Close() }()

		result, err := clientSession.CallTool(ctx, &mcp.CallToolParams{Name: "prompt_get", Arguments: map[string]any{"id": 1}})
		require.NoError(t, err)
		require.Equal(t, !grant, result.IsError)
	}
}
