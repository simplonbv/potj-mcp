package mcpserver_test

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"log/slog"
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
	"promptsonthejob.nl/mcp/internal/mcpserver"
	"promptsonthejob.nl/mcp/internal/model"
)

type promptRepository struct{}

func (promptRepository) SearchPrompts(_ context.Context, organization string, _ string, _ ...model.PromptFilter) ([]model.PromptEntry, int, bool, error) {
	if organization != "leiden" {
		return nil, 0, false, errors.New("unexpected organization " + organization)
	}
	return nil, 0, false, nil
}

func (promptRepository) GetPromptByID(_ context.Context, organization string, id int) (*model.Prompt, error) {
	if organization != "leiden" {
		return nil, errors.New("unexpected organization " + organization)
	}
	return &model.Prompt{PromptEntry: model.PromptEntry{ID: id}, Organization: organization}, nil
}

func TestHTTPToolScopes(t *testing.T) {
	server := mcpserver.NewMCPServer(slog.Default(), promptRepository{})
	stream := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{JSONResponse: true})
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
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	validator, err := auth.NewValidator(ctx, issuer.URL, issuer.URL, "gallery")
	require.NoError(t, err)
	handler := validator.Protect("https://example.com/.well-known/oauth-protected-resource", stream)

	tokenFor := func(scope, organization any) string {
		t.Helper()
		builder := jwt.NewBuilder().Issuer(issuer.URL).Audience([]string{"gallery"}).
			Subject("user").Expiration(time.Now().Add(time.Minute)).Claim("scope", scope)
		if organization != nil {
			builder = builder.Claim(auth.OrganizationClaim, organization)
		}
		claims, err := builder.Build()
		require.NoError(t, err)
		signed, err := jwt.Sign(claims, jwt.WithKey(jwa.EdDSA, signingKey))
		require.NoError(t, err)
		return string(signed)
	}
	token := func(scope any) string {
		t.Helper()
		return tokenFor(scope, map[string]any{"leiden": map[string]any{"id": "1234"}})
	}
	reader, noScope := token(auth.ScopePromptRead), token("")
	malformedScope := token([]string{"unrelated", auth.ScopePromptRead, "another"})

	var sessionID string
	post := func(token, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Accept", "application/json, text/event-stream")
		request.Header.Set("Mcp-Protocol-Version", "2025-11-25")
		if sessionID != "" {
			request.Header.Set("Mcp-Session-Id", sessionID)
		}
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}

	const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
	require.Equal(t, http.StatusUnauthorized, post("", initialize).Code)
	require.Equal(t, http.StatusUnauthorized, post("invalid", initialize).Code)
	for _, organization := range []any{nil, "", []string{"leiden", "utrecht"}, "Leiden", "org; drop table"} {
		require.Equal(t, http.StatusForbidden, post(tokenFor(auth.ScopePromptRead, organization), initialize).Code,
			"organization %v", organization)
	}
	response := post(reader, initialize)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	sessionID = response.Header().Get("Mcp-Session-Id")
	require.NotEmpty(t, sessionID)
	defer func() {
		request := httptest.NewRequest(http.MethodDelete, "/mcp", nil)
		request.Header.Set("Mcp-Session-Id", sessionID)
		request.Header.Set("Authorization", "Bearer "+reader)
		handler.ServeHTTP(httptest.NewRecorder(), request)
	}()
	require.Equal(t, http.StatusAccepted, post(reader, `{"jsonrpc":"2.0","method":"notifications/initialized"}`).Code)
	response = post(noScope, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), `"name":"prompt_get"`)

	for _, call := range []string{
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"prompt_search","arguments":{"query":"","categories":[],"tags":[],"featured":false,"offset":0,"batch_size":10}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"prompt_get","arguments":{"id":1}}}`,
	} {
		for _, denied := range []string{noScope, malformedScope} {
			response = post(denied, call)
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			require.Contains(t, response.Body.String(), `"isError":true`)
			require.Contains(t, response.Body.String(), "insufficient scope: prompt:read required")
		}
		response = post(reader, call)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		require.Contains(t, response.Body.String(), `"structuredContent"`)
		require.NotContains(t, response.Body.String(), `"isError":true`)
	}
}

func TestLocalToolScopes(t *testing.T) {
	for _, grant := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		serverCtx := ctx
		if grant {
			serverCtx = auth.WithStdioOrganization(auth.WithStdioScopes(ctx), "leiden")
		}
		server := mcpserver.NewMCPServer(slog.Default(), promptRepository{})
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
