# AGENTS.md

Go MCP server (`promptsonthejob.nl/mcp`) exposing a PostgreSQL-backed prompt
gallery over `stdio` or Streamable HTTP with OAuth/OIDC bearer auth.

## Commands

```sh
go build .          # builds ./mcp binary (gitignored)
go test ./...       # unit tests (uses pgxmock, no DB required)
golangci-lint run   # Go linter (CI uses v2.15.0)
docker build -f Containerfile -t potj/gomcp:dev .
```

Integration test against a disposable PostgreSQL with pgvector, such as the
`pgvector/pgvector` image (it creates and drops schemas `org_test`,
`org_other`, `org_nogrant`, tables `prompts_prompt`, `prompts_setting` and
`prompts_tag` in `public`, and role `potj_mcp_test`):

```sh
export POTJ_TEST_DSN=postgresql://postgres:postgres@127.0.0.1:5432/postgres
go test -tags integration ./internal/model/
```

Pre-commit and CI (`.github/workflows/ci.yaml`) run `golangci-lint` and
`markdownlint-cli2`. Keep Markdown files compliant (wrap at 80 chars, fenced
code block languages, blank lines around headings/lists/blocks, trailing
newline).

## Architecture

- `main.go`: `urfave/cli/v3` entrypoint configuring `DSN`, `AUDIENCE`,
  `ISSUER`, `URL`, `TRANSPORT` (`stdio` | `sse`), `PORT`, `ORGANIZATION` (stdio
  only), `PROMPTS_EMBEDDING_URL` (optional) and `METRICS_PORT` (default 9464,
  `0` is off, not used by stdio) and `WEB_URL` (the web platform, for the
  `link` of `prompt_get`), `SKILLS_DIR` and `SKILLS_TTL` (see
  [Skills](#skills)). Logs go to stderr: stdout is
  the MCP stream of the stdio transport. They are JSON when stderr is not a
  terminal, else colored text (`tint`); log with `slog`, never `log`. See
  [Logging](#logging).
  `runStdio` requires a reachable database and a valid organization.
  `runHTTP` creates the pool without requiring the database, serves
  `GET /healthz` (200, no DB) and `GET /readyz` (200 only when a DB ping
  succeeds, else 503), both unauthenticated, plus
  `/mcp` (`mcpserver.NewHTTPHandler` behind `validator.Protect`) and
  `/.well-known/oauth-protected-resource`, and shuts down gracefully on
  SIGTERM.
- `Containerfile`: multi-stage, `CGO_ENABLED=0` build on a digest-pinned
  `golang` image, digest-pinned `gcr.io/distroless/static-debian12:nonroot`
  runtime, UID/GID 65532, `TRANSPORT=sse`, `PORT=8000`. Writes nothing, so it
  runs with a read-only root filesystem. `.dockerignore` whitelists the Go
  sources and `skills/`, which goes to `/data/skills`.
- `internal/model/`: Data layer (`PromptRepository`,
  `PostgresPromptRepository`). Depends on a minimal `Connection` interface
  (`QueryRow`, `Query`) so repository methods can be unit-tested with
  `pgxmock/v6`. Every method takes the organization slug. Search filtering uses
  functional options (`PromptFilter`: `WithType`, `WithCategory`,
  `WithTags`, `WithFeatured`, `WithLimit`, `WithOffset`, `WithEmbedding`).
  Sentinel `ErrNotFound` and wrapped `DatabaseError`. The comment at the top of
  `prompt.go` documents the tables and the visibility rule.
- `internal/embeddings/`: client for the Text Embeddings Inference server that
  makes the embedding of a query, and the constants of the embedding model.
- `internal/skills/`: loads skills from files. See [Skills](#skills).
- `internal/health/`: `Liveness` and `Readiness` probe handlers.
- `internal/logging/`: adds the details of a request to log messages. See
  [Logging](#logging).
- `internal/metrics/`: OpenTelemetry meter provider and the handler for
  `/metrics`. See [Metrics](#metrics).
- `internal/mcpserver/`: `NewMCPServer` initializes the `go-sdk/mcp` server and
  registers tools via `tools.NewTools(...).Register(...)`.
  `NewHTTPHandler` serves it over Streamable HTTP. `skills.go` has the MCP
  extension for skills.
- `internal/mcpserver/tools/`: MCP tool structs and handlers (`prompt_search`,
  `prompt_get`, `category_list`, `tag_list`). Input/output schemas are derived
  from `json` and `jsonschema` struct tags via `mcp.AddTool`; fields without
  `omitempty` are required. Handlers check the scope, then resolve the
  organization with `auth.Organization`. Database errors are logged and
  returned as a generic message. The `link` of `prompt_get` is
  `<WEB_URL>/<slug>/apps/prompts/prompt/<id>/`, the prompt's page in
  kik-prompts, in the hub of the organization of the request.
  Every tool is annotated with `readOnly()`: Kik-OS only offers read-only
  tools to its model unless the server allows actions. A tool that changes
  something must not use it.
- `internal/auth/`:
  - `discovery.go`: `DiscoverJWKSURL` reads the JWKS URL from the metadata of
    `ISSUER`.
  - `validator.go`: `Validator` validates JWTs against `ISSUER`, `AUDIENCE`,
    and an eagerly refreshed `jwk.Cache` (fails startup if JWKS unreachable).
  - `organization.go`: `OrganizationFromClaim` accepts the `organization`
    claim only as a plain string holding a slug matching
    `^[a-z0-9][a-z0-9-]*$` (at most 59 characters, so the
    schema name fits PostgreSQL's 63 byte limit). `Organization` returns the
    slug of the current request (token for HTTP, `WithStdioOrganization` for
    stdio).
  - `middleware.go`: `NewTokenVerifier` stores the resolved slug in
    `TokenInfo.Extra`; `Protect` requires a valid bearer token (401) and a
    usable organization (403).
  - `scope.go`: Tool handlers check scopes on each call. Trusted stdio starts
    with all supported scopes.

## Search

`prompt_search` follows ADR-003 in prompts-on-the-job
(`doc/adr/003-prompt-search.md`) and must find the same prompts as
kik-prompts, in the same order. The reference is its `prompts/search.py` and
`prompts/embeddings.py`; keep these in step with it:

- `internal/model/words.go`: the common words and punctuation to ignore.
- `relevantPrompts` in `internal/model/prompt.go`: what is found. Every word in
  the title comes first, then every word anywhere, then a similar meaning.
- The model constants in `internal/embeddings/`. Changing the model is a
  coordinated release: see `docs/runbooks/change-embedding-model.md` in
  potj-deploy.

Without an embedding server, or if it fails or runs another model, a search
only looks at words. An empty query lists all prompts, featured and newest
first.

`category` and `tags` filter on ids (the keys of kik-prompts), as returned by
`category_list` and `tag_list`. A prompt must have all given tags.
`category_list` returns what an administrator saved in the settings of
kik-prompts; if it is empty, they still have to do that. Do not copy the names
of the categories to this repository. `tag_list` only returns tags of prompts
the organization can see. Titles are always Dutch.

The `type` parameter is accepted but ignored in the model for now, and the type
of every prompt is `user`. `promptSearchSchema` sets the valid values and
the default of `type`. The `#tag` and `n:author` searches of the gallery
are not supported.

## Skills

The server offers [Agent Skills](https://agentskills.io/specification) with the
MCP extension [`io.modelcontextprotocol/skills`][ext-skills]: `skills/list`,
`skills/get`, and all files as `skill://<name>/<path>` resources. They are the
same for every organization, and reading them needs the `prompt:read` scope.

To add a skill, create `skills/<name>/SKILL.md`, with the `name` and a
`description` in its frontmatter. Other files can be next to it. Use `feat:` or
`fix:` as the type of the pull request: otherwise there is no new release, and
the image keeps the old skills.

- Skills are read from `SKILLS_DIR` (default `/data/skills`) once, at startup.
  The server does not start if one is invalid; `TestOurSkills` checks those in
  this repository. Without skills it does not declare the extension.
- Names that start with a dot are ignored, and symlinks are refused.
- Clients can cache skills for `SKILLS_TTL` (default `1h`, `0` is off), so they
  can use old ones for that long after a release.
- Clients without the extension, such as the MCP client of Kik-OS, do not use
  the skills.
- Version 1.9.1 of the SDK does not support skills yet. A later one will, in
  `extensions/skills`: replace `registerSkills` with it then.

[ext-skills]: https://github.com/modelcontextprotocol/ext-skills

## Logging

Every message about a request has its `ip`, `user_agent` and `organization`, as
far as they are known. `logging.NewHandler` takes them from the context:

- Log with the `*Context` functions of `slog`, and do not add these yourself.
- Each tool call is logged with the name of the `tool`. Never log its arguments
  or a query: those can contain personal data.
- `ip` is the last address in `X-Forwarded-For` that is not internal, so a
  client can not make one up. A proxy with a public address is taken for the
  client.

## Metrics

`runHTTP` serves `GET /metrics` in the Prometheus format on `METRICS_PORT`,
without authentication. Never serve it on `PORT`: everything there is public.
With stdio no metrics are collected.

- Create instruments in constructors, with `otel.Meter(...)`. `runHTTP` sets
  the global meter provider before it calls them.
- Follow the OpenTelemetry semantic conventions for names and attributes.
- An attribute needs a small, fixed set of values. Never use a query, SQL, a
  prompt id or anything else a client chooses.
- `db.client.operation.duration`: latency per query. Give every query a name
  with `withQueryName` (`internal/model/metrics.go`); a query without one is
  not measured.
- `mcp.server.operation.duration`: latency and outcome per tool call.
- `potj.mcp.requests`: requests per organization, method and tool.
- `potj.mcp.skill.reads`: reads of skills per organization, method, skill and
  file (`SKILL.md` or `_OTHER`), and their outcome. Clients cache skills, so
  they are used more often than this. Not in `mcp.server.operation.duration`:
  the dashboard takes everything there for a tool call.
- Only these counters have the organization; on a histogram it would give too
  many series.
- Add a new tool to `tools.Exists`, or it is measured as `_OTHER`.
- `gen_ai.client.operation.duration`: latency and outcome per request to the
  embedding server. With an `error.type` that search only looked at words.
- Check metrics in tests with `internal/metrics/metricstest`.
- The Go runtime metrics have OpenTelemetry names, such as
  `go_goroutine_count`.

## Tenancy and data

- Prompts come from Kik-OS/kik-prompts (`prompts.Prompt`, table
  `prompts_prompt`, a "dual model"). With `KIK_TENANCY=schemas` a hub's
  prompts shared at "Hub" visibility live in schema `org_<slug>` (`-` becomes
  `_`, as `kik_os.tenancy.Schemas`); everything else lives in `public`.
- Visible to a member: `status = 'published'` rows of
  `org_<slug>.prompts_prompt`, plus `status = 'published' AND reach = 'all'`
  rows of `public.prompts_prompt`. Never drafts or archived prompts.
- Queries use quoted, schema-qualified names (`pgx.Identifier`), never
  `search_path`. The hub schema is expected to exist (hubs are provisioned
  before their organization can sign in); if it does not, or the role lacks
  `USAGE`/`SELECT`, the query fails with a `DatabaseError`.
- TLS to the issuer uses Go's default roots, so `SSL_CERT_FILE` /
  `SSL_CERT_DIR` add a custom CA on Linux. Nothing overrides the roots.
- The names of categories (`prompts_setting`) and tags (`prompts_tag`) are in
  `public`, shared by all hubs. `prompts_tag` also has tags of drafts and other
  hubs, so never return it unfiltered.

## Conventions and Quirks

- Formatting follows `.editorconfig`: tabs for `*.go`, 4 spaces elsewhere, LF.
- Model tests live in `package model_test` using `pgxmock.NewPool()` and
  `testify/assert` + `testify/require`.
- The Streamable HTTP handler is stateless: the SDK requires that for protocol
  version 2026-07-28. Replicas need no session affinity.
- A tool that has to ask the client something must return `InputRequests`, not
  call `ServerSession.Elicit`. Over HTTP this only works for clients with
  protocol version 2026-07-28 or later; older ones need a fallback. Do not
  trust the `RequestState` a client sends back.
- Tokens carry no Kik-OS user id, so authors do not see their own drafts here.
