package model

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Prompts live in the Kik-OS "Prompts" app (kik-prompts, model
// prompts.Prompt, table prompts_prompt). With KIK_TENANCY=schemas the table
// exists twice (a "dual model", prompts/kik_app.py and prompts/store.py):
//
//   - org_<slug>.prompts_prompt holds the prompts shared at "Hub" visibility
//     (status published, reach "hub"); only members of that hub see them.
//   - public.prompts_prompt holds everything else: drafts and archived
//     prompts (visible to their author only) and prompts shared with every
//     municipality (status published, reach "all").
//
// One id sequence spans both tables, so an id names one prompt.
//
// Visibility: the MCP server acts for a regular member of the organization
// and has no notion of the author (tokens carry no Kik-OS user id), so it
// shows exactly what the gallery shows every member (prompts.views
// GalleryView): published prompts of the member's own hub, plus published
// prompts with reach "all" from the central table. Drafts and archived
// prompts are never shown, not even to their author. Central rows must also
// have reach "all", so a misplaced hub-only prompt never leaks to every
// organization. The access level (public / restricted / sensitive) is advice
// to the prompt's user, not a secrecy level; the gallery shows those prompts
// to every member, so this server does as well.
const (
	promptTable   = "prompts_prompt"
	centralSchema = "public"
	maxBatchSize  = 500
)

type PromptEntry struct {
	ID          int    `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

type Prompt struct {
	PromptEntry
	// Organization is the slug of the hub a prompt is shared in, or empty for
	// a prompt shared with every organization.
	Organization string `json:"organization"`
	Category     string `json:"category"`
	Prompt       string `json:"prompt_text"`
	Featured     bool   `json:"featured"`
}

type promptQueryFilter struct {
	query      string
	categories []string
	tags       []string
	featured   bool
	limit      int
	offset     int
}

type PromptFilter func(*promptQueryFilter)

// WithLimit adds a search filter that limits the number of returned results.
func WithLimit(v int) PromptFilter {
	return func(f *promptQueryFilter) {
		if v > 0 {
			f.limit = min(v, maxBatchSize)
		}
	}
}

// WithOffset skips the first v results.
func WithOffset(v int) PromptFilter {
	return func(f *promptQueryFilter) {
		if v > 0 {
			f.offset = v
		}
	}
}

// WithCategories only returns prompts in one of the given categories.
func WithCategories(v ...string) PromptFilter {
	return func(f *promptQueryFilter) {
		for _, c := range v {
			if c = strings.TrimSpace(c); c != "" {
				f.categories = append(f.categories, c)
			}
		}
	}
}

// WithTags only returns prompts carrying at least one of the given tags
// (compared case-insensitively).
func WithTags(v ...string) PromptFilter {
	return func(f *promptQueryFilter) {
		for _, t := range v {
			if t = strings.TrimSpace(t); t != "" {
				f.tags = append(f.tags, strings.ToLower(t))
			}
		}
	}
}

// WithFeatured only returns featured prompts.
func WithFeatured() PromptFilter {
	return func(f *promptQueryFilter) {
		f.featured = true
	}
}

type PromptRepository interface {
	// Search for prompts visible to the given organization, filtered by
	// optional criteria
	//
	// Returns a tuple of:
	//  - the list of prompts
	//  - the offset of the next search batch (if any)
	//  - a flag indicating if there are more results
	//  - an error value
	SearchPrompts(ctx context.Context, organization string, query string, filters ...PromptFilter) ([]PromptEntry, int, bool, error)
	// GetPromptByID returns a prompt visible to the given organization, or
	// ErrNotFound.
	GetPromptByID(ctx context.Context, organization string, id int) (*Prompt, error)
}

type PostgresPromptRepository struct {
	conn Connection
}

func NewPostgresPromptRepository(conn Connection) PromptRepository {
	return PostgresPromptRepository{conn}
}

// hubTableQuery checks that the hub's prompt table exists and may be read.
// An organization without a schema (an unknown or not yet provisioned hub),
// or one whose schema this role has no USAGE on, has no prompts.
const hubTableQuery = `SELECT EXISTS (
	SELECT 1 FROM pg_catalog.pg_class c
	JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
	WHERE n.nspname = $1 AND c.relname = $2
		AND has_schema_privilege(n.oid, 'USAGE')
		AND has_table_privilege(c.oid, 'SELECT'))`

// hubTable returns the quoted, schema qualified name of the hub's prompt
// table, or "" when the organization has none.
func (r PostgresPromptRepository) hubTable(ctx context.Context, organization string) (string, error) {
	schema, ok := HubSchema(organization)
	if !ok {
		return "", nil
	}
	var exists bool
	if err := r.conn.QueryRow(ctx, hubTableQuery, schema, promptTable).Scan(&exists); err != nil {
		return "", &DatabaseError{err}
	}
	if !exists {
		return "", nil
	}
	return pgx.Identifier{schema, promptTable}.Sanitize(), nil
}

// visiblePrompts is a common table expression "visible" with the prompts a
// member of the hub whose (already quoted) prompt table is hubTable may see.
// See the comment at the top of this file.
func visiblePrompts(hubTable string) string {
	const columns = `id, title, COALESCE(NULLIF(description, ''), summary) AS description,
		summary, category, body, featured, tags, created_at`
	central := pgx.Identifier{centralSchema, promptTable}.Sanitize()
	return fmt.Sprintf(`WITH visible AS (
	SELECT %[1]s, true AS in_hub FROM %[2]s WHERE status = 'published'
	UNION ALL
	SELECT %[1]s, false AS in_hub FROM %[3]s WHERE status = 'published' AND reach = 'all'
)`, columns, hubTable, central)
}

// escapeLike escapes the LIKE wildcards in s (backslash is the default
// escape character in PostgreSQL).
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func (r PostgresPromptRepository) SearchPrompts(ctx context.Context, organization string, q string, args ...PromptFilter) ([]PromptEntry, int, bool, error) {
	flt := promptQueryFilter{query: q, limit: 50}
	for _, o := range args {
		o(&flt)
	}

	table, err := r.hubTable(ctx, organization)
	if err != nil || table == "" {
		return nil, 0, false, err
	}

	var where []string
	var params []any
	param := func(v any) string {
		params = append(params, v)
		return fmt.Sprintf("$%d", len(params))
	}
	// Every word of the query must appear in the title, description, summary
	// or text of the prompt.
	for _, word := range strings.Fields(flt.query) {
		p := param("%" + escapeLike(word) + "%")
		where = append(where, fmt.Sprintf(
			"(title ILIKE %[1]s OR description ILIKE %[1]s OR summary ILIKE %[1]s OR body ILIKE %[1]s)", p))
	}
	if len(flt.categories) > 0 {
		where = append(where, fmt.Sprintf("category = ANY(%s::text[])", param(flt.categories)))
	}
	if len(flt.tags) > 0 {
		where = append(where, fmt.Sprintf(
			"EXISTS (SELECT 1 FROM jsonb_array_elements_text(CASE WHEN jsonb_typeof(tags) = 'array' THEN tags ELSE '[]'::jsonb END) AS t(tag) WHERE lower(t.tag) = ANY(%s::text[]))",
			param(flt.tags)))
	}
	if flt.featured {
		where = append(where, "featured")
	}

	sql := visiblePrompts(table) + "\nSELECT id, title, description FROM visible"
	if len(where) > 0 {
		sql += "\nWHERE " + strings.Join(where, "\n\tAND ")
	}
	// Featured prompts first, then newest first like the gallery. One more
	// row than asked for tells whether there is another batch.
	sql += fmt.Sprintf("\nORDER BY featured DESC, created_at DESC, id DESC\nLIMIT %s OFFSET %s",
		param(flt.limit+1), param(flt.offset))

	rows, err := r.conn.Query(ctx, sql, params...)
	if err != nil {
		return nil, 0, false, &DatabaseError{err}
	}
	prompts, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (PromptEntry, error) {
		var p PromptEntry
		err := row.Scan(&p.ID, &p.Title, &p.Description)
		return p, err
	})
	if err != nil {
		return nil, 0, false, &DatabaseError{err}
	}

	if len(prompts) > flt.limit {
		return prompts[:flt.limit], flt.offset + flt.limit, true, nil
	}
	return prompts, 0, false, nil
}

func (r PostgresPromptRepository) GetPromptByID(ctx context.Context, organization string, id int) (*Prompt, error) {
	table, err := r.hubTable(ctx, organization)
	if err != nil {
		return nil, err
	}
	if table == "" {
		return nil, ErrNotFound
	}

	prompt := &Prompt{}
	var inHub bool
	err = r.conn.QueryRow(ctx, visiblePrompts(table)+`
SELECT id, title, description, category, body, featured, in_hub
FROM visible
WHERE id = $1`, id).Scan(
		&prompt.ID, &prompt.Title, &prompt.Description, &prompt.Category,
		&prompt.Prompt, &prompt.Featured, &inHub)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, &DatabaseError{err}
	}
	if inHub {
		prompt.Organization = organization
	}
	return prompt, nil
}
