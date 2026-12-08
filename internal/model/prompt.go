package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"promptsonthejob.nl/mcp/internal/embeddings"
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
//
// The category and tags of a prompt are keys. Their names are in the central
// schema, shared by all hubs:
//
//   - public.prompts_setting, in the row with an empty hub: tips->'categories'
//     is a list of {"key": ..., "names": {language: name}}. Until an
//     administrator saves the categories there is no list.
//   - public.prompts_tag: the key and names of every tag, including tags that
//     are only used in drafts or other hubs.
const (
	promptTable   = "prompts_prompt"
	centralSchema = "public"
	maxBatchSize  = 500
)

// PromptType tells how a prompt is used.
type PromptType string

const (
	PromptTypeUser   PromptType = "user"
	PromptTypeSystem PromptType = "system"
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
	// TODO: this is always PromptTypeUser until the database has a type.
	Type PromptType `json:"type"`
	// Category is the id of a Category.
	Category string `json:"category"`
	// Tags are the ids of Tags.
	Tags     []string `json:"tags"`
	Prompt   string   `json:"prompt_text"`
	Featured bool     `json:"featured"`
}

type promptQueryFilter struct {
	query      string
	embedding  []float32
	promptType PromptType
	category   string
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

// WithType only returns prompts of the given type.
//
// TODO: SearchPrompts ignores this until the database has a type.
func WithType(v PromptType) PromptFilter {
	return func(f *promptQueryFilter) {
		f.promptType = v
	}
}

// WithCategory only returns prompts in the category with the given id.
func WithCategory(v string) PromptFilter {
	return func(f *promptQueryFilter) {
		f.category = v
	}
}

// WithTags only returns prompts that have all tags with the given ids.
func WithTags(v ...string) PromptFilter {
	return func(f *promptQueryFilter) {
		f.tags = v
	}
}

// WithFeatured only returns featured prompts.
func WithFeatured() PromptFilter {
	return func(f *promptQueryFilter) {
		f.featured = true
	}
}

// WithEmbedding also finds prompts with a meaning close to that of the query.
// v is the embedding of the query; without one only its words are used.
func WithEmbedding(v []float32) PromptFilter {
	return func(f *promptQueryFilter) {
		f.embedding = v
	}
}

type PromptRepository interface {
	// Search for prompts visible to the given organization, filtered by
	// optional criteria. The results are sorted by relevance, or featured and
	// newest first if the query is empty.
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
	// ListCategories returns all categories, in the order set by the
	// administrators. They are the same for every organization.
	ListCategories(ctx context.Context, organization string) ([]Category, error)
	// ListTags returns the tags of the prompts visible to the given
	// organization, sorted by title.
	ListTags(ctx context.Context, organization string) ([]Tag, error)
}

type PostgresPromptRepository struct {
	conn Connection
}

func NewPostgresPromptRepository(conn Connection) PromptRepository {
	return PostgresPromptRepository{conn}
}

// hubTable returns the quoted, schema qualified name of the prompt table of
// the organization's hub. The hub schema is expected to exist (hubs are
// provisioned before their organization can sign in); if it does not, the
// query fails with a database error.
func hubTable(organization string) (string, error) {
	schema, ok := HubSchema(organization)
	if !ok {
		return "", fmt.Errorf("invalid organization %q", organization)
	}
	return pgx.Identifier{schema, promptTable}.Sanitize(), nil
}

// visiblePrompts is a common table expression "visible" with the prompts a
// member of the hub whose (already quoted) prompt table is hubTable may see.
// See the comment at the top of this file.
func visiblePrompts(hubTable string) string {
	const columns = `id, title, COALESCE(NULLIF(description, ''), summary) AS description,
		summary, category, body, featured, tags, created_at, embedding_vector, embedding_model`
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

// sqlParams collects the parameters of a query.
type sqlParams []any

// add returns the placeholder for v.
func (p *sqlParams) add(v any) string {
	*p = append(*p, v)
	return fmt.Sprintf("$%d", len(*p))
}

// relevantPrompts is a common table expression "found" with the visible
// prompts a search finds, following ADR-003 (prompts-on-the-job) and
// prompts/search.py (kik-prompts). A prompt is found if it contains every word
// of the query, in any order, or if its embedding is close enough to that of
// the query. text_match is 2 with every word in the title, 1 with every word
// anywhere in the text, and 0 if only the meaning is similar.
func relevantPrompts(flt promptQueryFilter, params *sqlParams) (string, error) {
	// A query with only common words has no text match.
	inTitle, inText := "false", "false"
	if words := searchWords(flt.query); len(words) > 0 {
		var title, text []string
		for _, word := range words {
			p := params.add("%" + escapeLike(word) + "%")
			title = append(title, "title ILIKE "+p)
			text = append(text, fmt.Sprintf(
				"(title ILIKE %[1]s OR description ILIKE %[1]s OR summary ILIKE %[1]s OR body ILIKE %[1]s)", p))
		}
		inTitle, inText = strings.Join(title, " AND "), strings.Join(text, " AND ")
	}

	distance, closeEnough := "NULL::float8", ""
	if flt.embedding != nil {
		// The text form of a pgvector value is a JSON list.
		vector, err := json.Marshal(flt.embedding)
		if err != nil {
			return "", fmt.Errorf("invalid embedding: %w", err)
		}
		// No distance to a vector of another model: it would mean nothing, or
		// fail on its size.
		distance = fmt.Sprintf(
			"CASE WHEN embedding_model = %s THEN embedding_vector OPERATOR(public.<=>) %s::text::public.vector END",
			params.add(embeddings.ModelName), params.add(string(vector)))
		closeEnough = fmt.Sprintf(" OR distance <= %s::float8", params.add(embeddings.MaxDistance))
	}

	return fmt.Sprintf(`, scored AS (
	SELECT id, title, description, category, tags, featured, created_at,
		CASE WHEN %s THEN 2 WHEN %s THEN 1 ELSE 0 END AS text_match,
		%s AS distance
	FROM visible
), found AS (
	SELECT * FROM scored WHERE text_match > 0%s
)`, inTitle, inText, distance, closeEnough), nil
}

func (r PostgresPromptRepository) SearchPrompts(ctx context.Context, organization string, q string, args ...PromptFilter) ([]PromptEntry, int, bool, error) {
	flt := promptQueryFilter{query: strings.TrimSpace(q), limit: 50}
	for _, o := range args {
		o(&flt)
	}

	table, err := hubTable(organization)
	if err != nil {
		return nil, 0, false, err
	}

	var params sqlParams
	sql := visiblePrompts(table)
	// Without a query: featured prompts first, then newest first.
	from, order := "visible", "featured DESC, created_at DESC, id DESC"
	if flt.query != "" {
		relevant, err := relevantPrompts(flt, &params)
		if err != nil {
			return nil, 0, false, err
		}
		sql += relevant
		// Prompts without a distance come last in their group.
		from, order = "found", "text_match DESC, distance ASC NULLS LAST, created_at DESC, id DESC"
	}
	sql += "\nSELECT id, title, description FROM " + from
	var where []string
	if flt.featured {
		where = append(where, "featured")
	}
	if flt.category != "" {
		where = append(where, "category = "+params.add(flt.category))
	}
	if len(flt.tags) > 0 {
		tags, err := json.Marshal(flt.tags)
		if err != nil {
			return nil, 0, false, fmt.Errorf("invalid tags: %w", err)
		}
		where = append(where, fmt.Sprintf("tags @> %s::jsonb", params.add(string(tags))))
	}
	if len(where) > 0 {
		sql += "\nWHERE " + strings.Join(where, " AND ")
	}
	// One more row than asked for tells whether there is another batch.
	sql += fmt.Sprintf("\nORDER BY %s\nLIMIT %s OFFSET %s",
		order, params.add(flt.limit+1), params.add(flt.offset))

	rows, err := r.conn.Query(withQueryName(ctx, "search_prompts"), sql, params...)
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
	table, err := hubTable(organization)
	if err != nil {
		return nil, err
	}

	prompt := &Prompt{Type: PromptTypeUser}
	var inHub bool
	err = r.conn.QueryRow(withQueryName(ctx, "get_prompt"), visiblePrompts(table)+`
SELECT id, title, description, category, tags, body, featured, in_hub
FROM visible
WHERE id = $1`, id).Scan(
		&prompt.ID, &prompt.Title, &prompt.Description, &prompt.Category,
		&prompt.Tags, &prompt.Prompt, &prompt.Featured, &inHub)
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
