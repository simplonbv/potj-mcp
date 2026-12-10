package mcpserver_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"promptsonthejob.nl/mcp/internal/auth"
	"promptsonthejob.nl/mcp/internal/mcpserver"
	"promptsonthejob.nl/mcp/internal/metrics/metricstest"
	"promptsonthejob.nl/mcp/internal/skills"
)

const (
	skillMain   = "---\nname: letter\ndescription: Write a letter\nlicense: EUPL-1.2\n---\n# Letter <b>é</b>\r\n"
	skillBinary = "\x89PNG\xff\x00"
)

func testSkills(t *testing.T) []*skills.Skill {
	t.Helper()
	catalog, err := skills.Load(fstest.MapFS{
		"letter/SKILL.md":   {Data: []byte(skillMain)},
		"letter/empty.txt":  {},
		"letter/img/a.png":  {Data: []byte(skillBinary)},
		"summary/SKILL.md":  {Data: []byte("---\nname: summary\ndescription: Summarize\n---\n")},
		"summary/my ë.json": {Data: []byte("{}")},
	})
	require.NoError(t, err)
	return catalog
}

// answer is the part of a JSON-RPC response that the tests look at.
type answer struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func decode(t *testing.T, response *httptest.ResponseRecorder) (a answer) {
	t.Helper()
	// The answer is JSON, or an event stream with one message.
	body := response.Body.String()
	start := strings.Index(body, "{")
	require.GreaterOrEqual(t, start, 0, body)
	require.NoError(t, json.NewDecoder(strings.NewReader(body[start:])).Decode(&a), body)
	return a
}

type testEntry struct {
	URI         string         `json:"uri"`
	Frontmatter map[string]any `json:"frontmatter"`
	Resources   []struct {
		URI    string `json:"uri"`
		Digest string `json:"digest"`
		Size   int    `json:"size"`
	} `json:"resources"`
}

type testSkillResult struct {
	ResultType string      `json:"resultType"`
	TTLMs      *int        `json:"ttlMs"`
	CacheScope string      `json:"cacheScope"`
	Skills     []testEntry `json:"skills"`
	Skill      testEntry   `json:"skill"`
	Contents   []struct {
		URI      string  `json:"uri"`
		MIMEType string  `json:"mimeType"`
		Text     *string `json:"text"`
		Blob     *string `json:"blob"`
	} `json:"contents"`
}

func TestHTTPSkills(t *testing.T) {
	for _, version := range []string{legacyVersion, modernVersion} {
		for _, ttl := range []time.Duration{0, time.Hour} {
			t.Run(fmt.Sprint(version, ttl), func(t *testing.T) {
				h := newTestHTTPWithSkills(t, testSkills(t), ttl)
				reader := h.token(t, auth.ScopePromptRead, "leiden")
				request := func(method string, params map[string]any) (result testSkillResult) {
					t.Helper()
					response := h.post(t, version, reader, method, params)
					require.Equal(t, http.StatusOK, response.Code, response.Body.String())
					a := decode(t, response)
					require.Nil(t, a.Error)
					require.NoError(t, json.Unmarshal(a.Result, &result))
					require.NotNil(t, result.TTLMs)
					require.EqualValues(t, ttl.Milliseconds(), *result.TTLMs)
					require.Equal(t, "private", result.CacheScope)
					if version == modernVersion {
						require.Equal(t, "complete", result.ResultType)
					}
					return result
				}

				request("resources/list", nil)
				list := request("skills/list", nil)
				require.Len(t, list.Skills, 2)
				require.Equal(t, "skill://letter/SKILL.md", list.Skills[0].URI)
				require.Equal(t, map[string]any{"name": "letter", "description": "Write a letter", "license": "EUPL-1.2"},
					list.Skills[0].Frontmatter)
				require.Len(t, list.Skills[0].Resources, 3)

				for _, entry := range list.Skills {
					require.Equal(t, entry, request("skills/get", map[string]any{"uri": entry.URI}).Skill)
					for _, file := range entry.Resources {
						contents := request("resources/read", map[string]any{"uri": file.URI}).Contents
						require.Len(t, contents, 1)
						require.Equal(t, file.URI, contents[0].URI)
						require.True(t, (contents[0].Text == nil) != (contents[0].Blob == nil), file.URI)
						var data []byte
						if contents[0].Text != nil {
							data = []byte(*contents[0].Text)
						} else {
							var err error
							data, err = base64.StdEncoding.DecodeString(*contents[0].Blob)
							require.NoError(t, err)
						}
						require.Len(t, data, file.Size, file.URI)
						require.Equal(t, file.Digest, fmt.Sprintf("sha256:%x", sha256.Sum256(data)), file.URI)
						switch file.URI {
						case "skill://letter/SKILL.md":
							require.Equal(t, "text/markdown", contents[0].MIMEType)
							require.Equal(t, skillMain, *contents[0].Text)
						case "skill://letter/img/a.png":
							require.Equal(t, "image/png", contents[0].MIMEType)
							require.NotNil(t, contents[0].Blob)
						}
					}
				}

				for _, invalid := range []struct{ method, uri string }{
					{"skills/get", "skill://letter"},
					{"skills/get", "skill://letter/img/a.png"},
					{"skills/get", "skill://unknown/SKILL.md"},
					{"resources/read", "skill://letter/../../../etc/passwd"},
					{"resources/read", "skill://letter/%2e%2e/summary/SKILL.md"},
					{"resources/read", "file:///etc/passwd"},
				} {
					a := decode(t, h.post(t, version, reader, invalid.method, map[string]any{"uri": invalid.uri}))
					require.NotNil(t, a.Error, invalid)
					require.Equal(t, -32602, a.Error.Code, invalid)
				}
				require.Equal(t, -32602, decode(t, h.post(t, version, reader, "skills/get", nil)).Error.Code)
			})
		}
	}
}

func TestHTTPSkillsScope(t *testing.T) {
	h := newTestHTTPWithSkills(t, testSkills(t), time.Hour)
	noScope := h.token(t, "", "leiden")
	for _, version := range []string{legacyVersion, modernVersion} {
		for _, method := range []string{"skills/list", "skills/get", "resources/list", "resources/read"} {
			params := map[string]any{}
			if method == "skills/get" || method == "resources/read" {
				params["uri"] = "skill://letter/SKILL.md"
			}
			response := h.post(t, version, noScope, method, params)
			a := decode(t, response)
			require.NotNil(t, a.Error, "%s %s", version, method)
			require.Equal(t, "insufficient scope: prompt:read required", a.Error.Message)
			require.NotContains(t, response.Body.String(), "Write a letter")
		}
		require.Contains(t, h.post(t, version, noScope, "tools/list", nil).Body.String(), `"name":"prompt_get"`)
	}
}

func TestHTTPSkillsCapabilities(t *testing.T) {
	initialize := map[string]any{
		"protocolVersion": legacyVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "test", "version": "1"},
	}
	for name, tc := range map[string]struct {
		catalog []*skills.Skill
		want    string
	}{
		"skills":    {testSkills(t), `{"tools":{},"resources":{},"extensions":{"io.modelcontextprotocol/skills":{}}}`},
		"no skills": {nil, `{"tools":{}}`},
	} {
		t.Run(name, func(t *testing.T) {
			h := newTestHTTPWithSkills(t, tc.catalog, time.Hour)
			reader := h.token(t, auth.ScopePromptRead, "leiden")
			for _, response := range []*httptest.ResponseRecorder{
				h.post(t, legacyVersion, reader, "initialize", initialize),
				h.post(t, modernVersion, reader, "server/discover", nil),
			} {
				var result struct {
					Capabilities json.RawMessage `json:"capabilities"`
				}
				require.NoError(t, json.Unmarshal(decode(t, response).Result, &result))
				require.JSONEq(t, tc.want, string(result.Capabilities))
			}
			if tc.catalog == nil {
				require.Equal(t, -32601, decode(t, h.post(t, modernVersion, reader, "skills/list", nil)).Error.Code)
			}
		})
	}
}

func TestSkillMetrics(t *testing.T) {
	recorded := metricstest.New(t)
	h := newTestHTTPWithSkills(t, testSkills(t), time.Hour)
	leiden, delft := h.token(t, auth.ScopePromptRead, "leiden"), h.token(t, auth.ScopePromptRead, "delft")
	read := func(token, method, uri string) {
		h.post(t, modernVersion, token, method, map[string]any{"uri": uri})
	}

	read(leiden, "resources/read", "skill://letter/SKILL.md")
	read(leiden, "resources/read", "skill://letter/SKILL.md")
	read(delft, "resources/read", "skill://letter/SKILL.md")
	read(leiden, "resources/read", "skill://letter/empty.txt")
	read(leiden, "resources/read", "skill://letter/img/a.png")
	read(leiden, "skills/get", "skill://summary/SKILL.md")
	// Failures: unknown files, and no scope.
	read(leiden, "resources/read", "skill://made-up-1/SKILL.md")
	read(leiden, "resources/read", "skill://made-up-2/SKILL.md")
	read(leiden, "skills/get", "skill://made-up-3/SKILL.md")
	h.post(t, modernVersion, leiden, "skills/get", nil)
	read(h.token(t, "", "leiden"), "resources/read", "skill://letter/SKILL.md")
	// Not reads.
	h.post(t, modernVersion, leiden, "skills/list", nil)
	h.post(t, modernVersion, leiden, "resources/list", nil)

	const get, resource = "mcp.method.name=skills/get,", "mcp.method.name=resources/read,"
	assert.Equal(t, map[string]int{
		resource + "potj.organization=leiden,potj.skill.file=SKILL.md,potj.skill.name=letter":                        2,
		resource + "potj.organization=delft,potj.skill.file=SKILL.md,potj.skill.name=letter":                         1,
		resource + "potj.organization=leiden,potj.skill.file=_OTHER,potj.skill.name=letter":                          2,
		get + "potj.organization=leiden,potj.skill.file=SKILL.md,potj.skill.name=summary":                            1,
		"error.type=-32602," + resource + "potj.organization=leiden,potj.skill.file=_OTHER,potj.skill.name=_OTHER":   2,
		"error.type=-32602," + get + "potj.organization=leiden,potj.skill.file=_OTHER,potj.skill.name=_OTHER":        2,
		"error.type=-32600," + resource + "potj.organization=leiden,potj.skill.file=SKILL.md,potj.skill.name=letter": 1,
	}, recorded.Counts(t, "potj.mcp.skill.reads"))
	assert.Empty(t, recorded.Counts(t, "mcp.server.operation.duration"))
	assert.Equal(t, 1, recorded.Counts(t, "potj.mcp.requests")["mcp.method.name=skills/list,potj.organization=leiden"])
}

// The stdio transport has no token.
func TestLocalSkills(t *testing.T) {
	for _, grant := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		serverCtx := ctx
		if grant {
			serverCtx = auth.WithStdioOrganization(auth.WithStdioScopes(ctx), "leiden")
		}
		server := mcpserver.NewMCPServer(slog.Default(), promptRepository{}, nil, webURL, testSkills(t), time.Hour)
		serverTransport, clientTransport := mcp.NewInMemoryTransports()
		serverSession, err := server.Connect(serverCtx, serverTransport, nil)
		require.NoError(t, err)
		defer func() { _ = serverSession.Close() }()
		client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
		clientSession, err := client.Connect(ctx, clientTransport, nil)
		require.NoError(t, err)
		defer func() { _ = clientSession.Close() }()

		_, err = clientSession.ReadResource(ctx, &mcp.ReadResourceParams{URI: "skill://letter/SKILL.md"})
		require.Equal(t, grant, err == nil, "%v", err)
	}
}
