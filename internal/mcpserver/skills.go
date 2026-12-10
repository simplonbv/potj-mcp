package mcpserver

import (
	"context"
	"encoding/json"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"promptsonthejob.nl/mcp/internal/auth"
	"promptsonthejob.nl/mcp/internal/skills"
)

// The MCP extension for skills:
// https://github.com/modelcontextprotocol/ext-skills/blob/main/specification/beta/skills.mdx
// Newer versions of the SDK have a package for it, which can replace this.
const (
	skillsExtension  = "io.modelcontextprotocol/skills"
	methodListSkills = "skills/list"
	methodGetSkill   = "skills/get"

	methodListResources = "resources/list"
	methodReadResource  = "resources/read"
)

type skillFile struct {
	URI    string `json:"uri"`
	Digest string `json:"digest"`
	Size   int    `json:"size"`
}

type skillEntry struct {
	URI         string          `json:"uri"`
	Frontmatter json.RawMessage `json:"frontmatter"`
	Resources   []skillFile     `json:"resources"`
}

type listSkillsParams struct {
	mcp.ParamsBase
}

type listSkillsResult struct {
	mcp.ResultBase
	mcp.Cacheable
	ResultType string        `json:"resultType"`
	Skills     []*skillEntry `json:"skills"`
}

type getSkillParams struct {
	mcp.ParamsBase
	URI string `json:"uri"`
}

type getSkillResult struct {
	mcp.ResultBase
	mcp.Cacheable
	ResultType string      `json:"resultType"`
	Skill      *skillEntry `json:"skill"`
}

const resultComplete = "complete"

// skillsCacheable lets clients cache skills for the given time. Private, because
// reading skills needs a token.
func skillsCacheable(ttl time.Duration) mcp.Cacheable {
	return mcp.Cacheable{TTLMs: int(ttl.Milliseconds()), CacheScope: "private"}
}

// registerSkills adds the skills and their files to the server. Clients can
// cache them for the given time.
func registerSkills(server *mcp.Server, catalog []*skills.Skill, ttl time.Duration) {
	cacheable := skillsCacheable(ttl)
	entries := make([]*skillEntry, 0, len(catalog))
	byURI := make(map[string]*skillEntry, len(catalog))
	for _, skill := range catalog {
		entry := &skillEntry{URI: skill.URI(), Frontmatter: skill.Frontmatter}
		for _, file := range skill.Files {
			entry.Resources = append(entry.Resources, skillFile{file.URI, file.Digest, len(file.Data)})
			addSkillFile(server, skill, &file, cacheable)
		}
		entries = append(entries, entry)
		byURI[entry.URI] = entry
	}

	addMethod(server, methodListSkills, func(context.Context, *mcp.ServerSession, *listSkillsParams) (*listSkillsResult, error) {
		return &listSkillsResult{Cacheable: cacheable, ResultType: resultComplete, Skills: entries}, nil
	})
	addMethod(server, methodGetSkill, func(_ context.Context, _ *mcp.ServerSession, params *getSkillParams) (*getSkillResult, error) {
		// A request can have no params at all.
		if params != nil {
			if entry := byURI[params.URI]; entry != nil {
				return &getSkillResult{Cacheable: cacheable, ResultType: resultComplete, Skill: entry}, nil
			}
		}
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "no such skill"}
	})
}

func addSkillFile(server *mcp.Server, skill *skills.Skill, file *skills.File, cacheable mcp.Cacheable) {
	resource := &mcp.Resource{
		URI:      file.URI,
		Name:     skill.Name + "/" + file.Path,
		MIMEType: file.MIMEType,
		Size:     int64(len(file.Data)),
	}
	if file.Path == skills.MainFile {
		resource.Description = skill.Description
	}
	contents := mcp.ResourceContents{URI: file.URI, MIMEType: file.MIMEType}
	// The SDK leaves out an empty text, but contents must have a text or a blob.
	if len(file.Data) > 0 && file.IsText() {
		contents.Text = string(file.Data)
	} else {
		contents.Blob = append([]byte{}, file.Data...)
	}
	server.AddResource(resource, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		// A copy: the SDK and middleware can change a result.
		c := contents
		return &mcp.ReadResourceResult{Cacheable: cacheable, Contents: []*mcp.ResourceContents{&c}}, nil
	})
}

// addMethod adds a method that is not in the MCP specification itself.
func addMethod[P interface {
	*T
	mcp.Params
}, R mcp.Result, T any](server *mcp.Server, method string, handler func(context.Context, *mcp.ServerSession, P) (R, error)) {
	if err := mcp.AddReceivingCustomMethod(server, method, handler); err != nil {
		// Only if the specification has this method.
		panic(err)
	}
}

// skillScopeMiddleware checks the scope for skills. This can not be done in the
// handlers, which do not get the token for methods the SDK does not know.
func skillScopeMiddleware() mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			switch method {
			case methodListSkills, methodGetSkill, methodListResources, methodReadResource:
				if err := auth.RequireScope(ctx, req, auth.ScopePromptRead); err != nil {
					return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidRequest, Message: err.Error()}
				}
			}
			return next(ctx, method, req)
		}
	}
}

// skillLabels are the values of the metric attributes for a file of a skill.
type skillLabels struct {
	skill string
	file  string
}

// otherLabel replaces names that would give a metric too many series.
const otherLabel = "_OTHER"

func newSkillLabels(catalog []*skills.Skill) map[string]skillLabels {
	labels := map[string]skillLabels{}
	for _, skill := range catalog {
		for _, file := range skill.Files {
			label := skillLabels{skill.Name, otherLabel}
			if file.Path == skills.MainFile {
				label.file = skills.MainFile
			}
			labels[file.URI] = label
		}
	}
	return labels
}

// skillURI returns the URI in a request to read a skill or one of its files.
// The second value is false for all other requests.
func skillURI(req mcp.Request) (string, bool) {
	switch r := req.(type) {
	case *mcp.ReadResourceRequest:
		if r.Params != nil {
			return r.Params.URI, true
		}
		return "", true
	case *mcp.ServerRequest[*getSkillParams]:
		if r.Params != nil {
			return r.Params.URI, true
		}
		return "", true
	}
	return "", false
}
