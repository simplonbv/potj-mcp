# AGENTS.md

Go MCP server (`promptsonthejob.nl/mcp`) exposing a PostgreSQL-backed prompt
gallery over `stdio` or Streamable HTTP with OAuth/OIDC bearer auth.

## Commands

```sh
go build .          # builds ./mcp binary (gitignored)
go test ./...       # unit tests (uses pgxmock, no DB required)
golangci-lint run   # Go linter (CI uses v2.15.0)
```

Pre-commit and CI (`.github/workflows/ci.yaml`) run `golangci-lint` and
`markdownlint-cli2`. Keep Markdown files compliant (wrap at 80 chars, fenced
code block languages, blank lines around headings/lists/blocks, trailing
newline).

## Architecture

- `main.go`: `urfave/cli/v3` entrypoint configuring `DSN`, `AUDIENCE`,
  `ISSUER`, `URL`, `TRANSPORT` (`stdio` | `sse`), `PORT` and `ORGANIZATION`
  (stdio only; required there). Connects to
  Postgres, builds `mcpserver.NewMCPServer`, and runs either `StdioTransport`
  or `mcp.NewStreamableHTTPHandler` on `/mcp` plus
  `/.well-known/oauth-protected-resource`.
- `internal/model/`: Data layer (`PromptRepository`,
  `PostgresPromptRepository`). Depends on a minimal `Connection` interface
  (`QueryRow`) so repository methods can be unit-tested with `pgxmock/v6`.
  Search filtering uses functional options (`PromptFilter`: `WithQuery`,
  `WithCategory`, `WithTag`, `WithLimit`, `WithOffset`). Sentinel `ErrNotFound`
  and wrapped `DatabaseError`.
- `internal/mcpserver/`: `NewMCPServer` initializes the `go-sdk/mcp` server and
  registers tools via `tools.NewTools(logger, promptRepository).Register(...)`.
- `internal/mcpserver/tools/`: MCP tool structs and handlers (`prompt_search`,
  `prompt_get`). Input/output schemas are derived from `json` and `jsonschema`
  struct tags via `mcp.AddTool`.
- `internal/auth/`:
  - `validator.go`: `Validator` validates JWTs against `ISSUER`, `AUDIENCE`,
    and an eagerly refreshed `jwk.Cache` (fails startup if JWKS unreachable).
  - `organization.go`: `OrganizationFromClaim` resolves the `organization`
    claim (string, list of strings, or object keyed by alias) to exactly one
    slug matching `^[a-z0-9][a-z0-9-]*$` (at most 59 characters, so the
    schema name fits PostgreSQL's 63 byte limit). `Organization` returns the
    slug of the current request (token for HTTP, `WithStdioOrganization` for
    stdio).
  - `middleware.go`: `NewTokenVerifier` stores the resolved slug in
    `TokenInfo.Extra`; `Protect` requires a valid bearer token (401) and a
    usable organization (403).
  - `scope.go`: Tool handlers check scopes on each call. Trusted stdio starts
    with all supported scopes.
  - `oauth.go`: PKCE `OAuthHandler` (currently unwired in `main.go`).

## Conventions and Quirks

- Formatting follows `.editorconfig`: tabs for `*.go`, 4 spaces elsewhere, LF.
- Model tests live in `package model_test` using `pgxmock.NewPool()` and
  `testify/assert` + `testify/require`.
- Note existing WIP/quirks in the codebase before changing related code:
  - `internal/model/prompt.go`: `SearchPrompts` is currently a stub returning
    `nil, 0, false, nil`; `GetPromptByID` only selects `title`.
  - `internal/mcpserver/tools/prompt_get.go`: `PromptGetOutput.Category` is
    not populated from `prompt.Category`; `PromptSearch` ignores
    `input.Featured` and `input.BatchSize`.
