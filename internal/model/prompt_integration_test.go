//go:build integration

// Integration test against a real PostgreSQL. It creates (and drops) the
// schemas org_test, org_other, org_nogrant and the tables prompts_prompt,
// prompts_setting and prompts_tag in public, so only run it against a disposable database. It needs pgvector:
//
//	docker run --rm -e POSTGRES_PASSWORD=postgres -p 127.0.0.1:5432:5432 \
//	    docker.io/pgvector/pgvector:0.8.7-pg19-trixie
//
//	POTJ_TEST_DSN=postgresql://postgres:postgres@localhost:5432/postgres \
//	    go test -tags integration ./internal/model/
//
// The tables are a minimal copy of kik-prompts' models.
package model_test

import (
	"context"
	"fmt"
	"math"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"promptsonthejob.nl/mcp/internal/embeddings"
	"promptsonthejob.nl/mcp/internal/metrics/metricstest"
	"promptsonthejob.nl/mcp/internal/model"
)

const integrationTable = `(
	id bigint PRIMARY KEY DEFAULT nextval('public.prompts_prompt_id_seq'),
	user_id bigint NOT NULL,
	title varchar(200) NOT NULL,
	category varchar(40) NOT NULL,
	summary text NOT NULL,
	description text NOT NULL,
	body text NOT NULL,
	status varchar(12) NOT NULL,
	access varchar(12) NOT NULL DEFAULT 'public',
	reach varchar(8) NOT NULL,
	featured boolean NOT NULL,
	tags jsonb NOT NULL,
	created_at timestamptz NOT NULL,
	updated_at timestamptz NOT NULL DEFAULT now(),
	embedding_vector public.vector,
	embedding_model varchar(200) NOT NULL DEFAULT ''
)`

// integrationPool returns a pool for the role of the MCP server, and one for
// the owner of the tables.
func integrationPool(t *testing.T) (*pgxpool.Pool, *pgxpool.Pool) {
	t.Helper()
	dsn := os.Getenv("POTJ_TEST_DSN")
	if dsn == "" {
		t.Skip("POTJ_TEST_DSN not set")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(admin.Close)

	setup := []string{
		`CREATE EXTENSION IF NOT EXISTS vector WITH SCHEMA public`,
		`DROP SCHEMA IF EXISTS org_test, org_other, org_nogrant CASCADE`,
		`DROP TABLE IF EXISTS public.prompts_prompt, public.prompts_setting, public.prompts_tag`,
		`DROP SEQUENCE IF EXISTS public.prompts_prompt_id_seq`,
		`DO $$ BEGIN CREATE ROLE potj_mcp_test LOGIN PASSWORD 'test'; EXCEPTION WHEN duplicate_object THEN NULL; END $$`,
		`CREATE SEQUENCE public.prompts_prompt_id_seq`,
		`CREATE TABLE public.prompts_prompt ` + integrationTable,
		`CREATE TABLE public.prompts_setting (hub varchar(100) NOT NULL UNIQUE, tips jsonb NOT NULL)`,
		`CREATE TABLE public.prompts_tag (key varchar(80) NOT NULL UNIQUE, names jsonb NOT NULL)`,
		`CREATE SCHEMA org_test`,
		`CREATE TABLE org_test.prompts_prompt ` + integrationTable,
		`CREATE SCHEMA org_other`,
		`CREATE TABLE org_other.prompts_prompt ` + integrationTable,
		`CREATE SCHEMA org_nogrant`,
		`CREATE TABLE org_nogrant.prompts_prompt ` + integrationTable,
		`GRANT USAGE ON SCHEMA public, org_test, org_other TO potj_mcp_test`,
		`GRANT SELECT ON public.prompts_prompt, public.prompts_setting, public.prompts_tag,
			org_test.prompts_prompt, org_other.prompts_prompt TO potj_mcp_test`,
	}
	for _, sql := range setup {
		_, err := admin.Exec(ctx, sql)
		require.NoError(t, err, sql)
	}
	insert := func(schema string, id int, title, status, reach string, featured bool, tags string, age int) {
		_, err := admin.Exec(ctx, fmt.Sprintf(`INSERT INTO %s.prompts_prompt
			(id, user_id, title, category, summary, description, body, status, reach, featured, tags, created_at)
			VALUES ($1, 1, $2::text, 'recipe', 'summary of '||$2::text, '', 'body of '||$2::text, $3, $4, $5, $6::jsonb,
				now() - make_interval(hours => $7))`, schema),
			id, title, status, reach, featured, tags, age)
		require.NoError(t, err)
	}
	insert("org_test", 1, "Hub cake", "published", "hub", false, `["food"]`, 1)
	insert("org_test", 2, "Hub featured", "published", "hub", true, `[]`, 5)
	insert("public", 3, "Central cake 100%", "published", "all", false, `["food","baking"]`, 2)
	insert("public", 4, "Central draft cake", "draft", "hub", false, `["secret"]`, 1)
	insert("public", 5, "Central archived cake", "archived", "all", false, `[]`, 1)
	insert("public", 6, "Misplaced hub cake", "published", "hub", false, `[]`, 1)
	insert("org_other", 7, "Other hub cake", "published", "hub", false, `["elsewhere"]`, 1)
	insert("org_nogrant", 8, "No grant cake", "published", "hub", false, `[]`, 1)

	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	cfg.ConnConfig.User = "potj_mcp_test"
	cfg.ConnConfig.Password = "test"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return pool, admin
}

func ids(prompts []model.PromptEntry) []int {
	out := []int{}
	for _, p := range prompts {
		out = append(out, p.ID)
	}
	return out
}

func TestIntegration(t *testing.T) {
	ctx := context.Background()
	pool, _ := integrationPool(t)
	repository := model.NewPostgresPromptRepository(pool)

	search := func(org, q string, filters ...model.PromptFilter) []int {
		t.Helper()
		prompts, _, _, err := repository.SearchPrompts(ctx, org, q, filters...)
		require.NoError(t, err)
		return ids(prompts)
	}

	// Featured first, then newest first; drafts, archived, misplaced and other
	// hubs' prompts never show.
	assert.Equal(t, []int{2, 1, 3}, search("test", ""))
	assert.Equal(t, []int{1, 3}, search("test", "cake"))
	assert.Equal(t, []int{3}, search("test", "100%"))
	assert.Equal(t, []int{}, search("test", "_"))
	assert.Equal(t, []int{2}, search("test", "", model.WithFeatured()))
	assert.Equal(t, []int{7, 3}, search("other", ""))
	// Unknown hub, or a schema this role may not use: a database error.
	// Hubs are provisioned before their organization can sign in, so this
	// does not happen in a correctly set up installation.
	for _, org := range []string{"unknown", "nogrant"} {
		_, _, _, err := repository.SearchPrompts(ctx, org, "")
		var dbErr *model.DatabaseError
		assert.ErrorAs(t, err, &dbErr, org)
	}

	prompts, next, more, err := repository.SearchPrompts(ctx, "test", "", model.WithLimit(2))
	require.NoError(t, err)
	assert.Equal(t, []int{2, 1}, ids(prompts))
	assert.True(t, more)
	assert.Equal(t, 2, next)
	prompts, _, more, err = repository.SearchPrompts(ctx, "test", "", model.WithLimit(2), model.WithOffset(next))
	require.NoError(t, err)
	assert.Equal(t, []int{3}, ids(prompts))
	assert.False(t, more)

	prompt, err := repository.GetPromptByID(ctx, "test", 1)
	require.NoError(t, err)
	assert.Equal(t, &model.Prompt{
		PromptEntry:  model.PromptEntry{ID: 1, Title: "Hub cake", Description: "summary of Hub cake"},
		Organization: "test",
		Type:         model.PromptTypeUser,
		Category:     "recipe",
		Tags:         []string{"food"},
		Prompt:       "body of Hub cake",
	}, prompt)
	prompt, err = repository.GetPromptByID(ctx, "test", 3)
	require.NoError(t, err)
	assert.Equal(t, "", prompt.Organization)
	for _, id := range []int{4, 5, 6, 7, 8} {
		_, err = repository.GetPromptByID(ctx, "test", id)
		assert.ErrorIs(t, err, model.ErrNotFound, "id %d", id)
	}
	_, err = repository.GetPromptByID(ctx, "unknown", 1)
	var dbErr *model.DatabaseError
	assert.ErrorAs(t, err, &dbErr)
}

func TestIntegrationCategoriesAndTags(t *testing.T) {
	ctx := context.Background()
	pool, admin := integrationPool(t)
	repository := model.NewPostgresPromptRepository(pool)
	exec := func(sql string) {
		t.Helper()
		_, err := admin.Exec(ctx, sql)
		require.NoError(t, err)
	}

	for _, setup := range []string{
		`INSERT INTO public.prompts_setting VALUES ('test', '{"categories": [{"key": "wrong", "names": {}}]}')`,
		`INSERT INTO public.prompts_setting VALUES ('', '{"order": []}')`,
	} {
		exec(setup)
		categories, err := repository.ListCategories(ctx, "test")
		require.NoError(t, err)
		assert.Empty(t, categories)
	}
	exec(`UPDATE public.prompts_setting SET tips = '{"categories": [
		{"key": "recipe", "names": {"nl": "Recepten", "en": "Recipes"}}, {"key": "other", "names": {}}]}' WHERE hub = ''`)
	categories, err := repository.ListCategories(ctx, "test")
	require.NoError(t, err)
	assert.Equal(t, []model.Category{{ID: "recipe", Title: "Recepten"}, {ID: "other", Title: "other"}}, categories)

	// No tags of drafts or other hubs.
	exec(`INSERT INTO public.prompts_tag VALUES ('food', '{"nl": "Eten", "en": "Food"}'), ('baking', '{"en": "Baking!"}'),
		('secret', '{"nl": "Geheim"}'), ('elsewhere', '{"nl": "Elders"}'), ('unused', '{"nl": "Ongebruikt"}')`)
	tags, err := repository.ListTags(ctx, "test")
	require.NoError(t, err)
	assert.Equal(t, []model.Tag{{ID: "baking", Title: "Baking"}, {ID: "food", Title: "Eten"}}, tags)
	// A tag missing from prompts_tag is still listed.
	exec(`DELETE FROM public.prompts_tag WHERE key = 'elsewhere'`)
	tags, err = repository.ListTags(ctx, "other")
	require.NoError(t, err)
	assert.Equal(t, []model.Tag{{ID: "baking", Title: "Baking"}, {ID: "elsewhere", Title: "Elsewhere"}, {ID: "food", Title: "Eten"}}, tags)

	exec(`UPDATE org_test.prompts_prompt SET category = 'other' WHERE id = 1`)
	for _, tc := range []struct {
		query   string
		filters []model.PromptFilter
		want    []int
	}{
		{"", []model.PromptFilter{model.WithCategory("recipe")}, []int{2, 3}},
		{"cake", []model.PromptFilter{model.WithCategory("recipe")}, []int{3}},
		{"", []model.PromptFilter{model.WithCategory("unknown")}, []int{}},
		{"", []model.PromptFilter{model.WithTags("food")}, []int{1, 3}},
		{"", []model.PromptFilter{model.WithTags("food", "baking")}, []int{3}},
		{"cake", []model.PromptFilter{model.WithTags("baking", "food")}, []int{3}},
		{"", []model.PromptFilter{model.WithTags("food", "unknown")}, []int{}},
		{"cake", []model.PromptFilter{model.WithCategory("other"), model.WithTags("food")}, []int{1}},
		{"", []model.PromptFilter{model.WithTags("secret")}, []int{}},
	} {
		prompts, _, _, err := repository.SearchPrompts(ctx, "test", tc.query, tc.filters...)
		require.NoError(t, err)
		assert.Equal(t, tc.want, ids(prompts), "%+v", tc)
	}
}

func TestIntegrationRelevance(t *testing.T) {
	ctx := context.Background()
	pool, admin := integrationPool(t)
	repository := model.NewPostgresPromptRepository(pool)
	_, err := admin.Exec(ctx, `TRUNCATE public.prompts_prompt, org_test.prompts_prompt, org_other.prompts_prompt`)
	require.NoError(t, err)

	// insert adds a prompt at the given cosine distance from the query vector
	// [1, 0]; no model means no embedding. A higher id is newer.
	insert := func(schema string, id int, title, body, embeddingModel string, distance float64, featured bool) {
		t.Helper()
		var vector *string
		if embeddingModel != "" {
			cos := 1 - distance
			v := fmt.Sprintf("[%f,%f]", cos, math.Sqrt(1-cos*cos))
			if embeddingModel != embeddings.ModelName {
				v = "[1,0,0]"
			}
			vector = &v
		}
		reach := "hub"
		if schema == "public" {
			reach = "all"
		}
		_, err := admin.Exec(ctx, fmt.Sprintf(`INSERT INTO %s.prompts_prompt
			(id, user_id, title, category, summary, description, body, status, reach, featured, tags, created_at,
				embedding_vector, embedding_model)
			VALUES ($1::int, 1, $2, '', '', '', $3, 'published', $4, $5, '[]', now() + make_interval(hours => $1::int),
				$6::text::public.vector, $7)`, schema),
			id, title, body, reach, featured, vector, embeddingModel)
		require.NoError(t, err)
	}
	const current = embeddings.ModelName
	insert("public", 1, "Verslag maken", "", current, 0.30, false)
	insert("org_test", 2, "Vergaderverslag controleren", "", current, 0.36, false)
	insert("public", 3, "Verslag zonder embedding", "", "", 0, false)
	insert("org_test", 4, "Verslag met oud model", "", "old/model", 0, false)
	insert("public", 5, "Actiepunten", "Uit het verslag.", current, 0.90, true)
	insert("org_test", 6, "Notulen uitwerken", "", current, 0.33, true)
	insert("public", 7, "Agenda", "", current, 0.46, false)
	insert("public", 8, "Planning", "", current, 0.48, true)
	insert("org_test", 9, "Oud model", "", "old/model", 0, false)
	insert("org_other", 10, "Verslag elders", "", current, 0, false)

	vector := model.WithEmbedding([]float32{1, 0})
	search := func(q string, filters ...model.PromptFilter) []int {
		t.Helper()
		prompts, _, _, err := repository.SearchPrompts(ctx, "test", q, filters...)
		require.NoError(t, err)
		return ids(prompts)
	}
	all := []int{1, 2, 4, 3, 5, 6, 7}
	assert.Equal(t, all, search("verslag", vector))
	assert.Equal(t, all, search("Het VERSLAG?", vector))
	assert.Equal(t, []int{5, 6}, search("verslag", vector, model.WithFeatured()))
	// Words in any order, and only the meaning of common words.
	assert.Equal(t, []int{2}, search("controleren verga"))
	assert.Equal(t, []int{1, 6, 2, 7}, search("de het", vector))
	// Without an embedding.
	assert.Equal(t, []int{4, 3, 2, 1, 5}, search("verslag"))
	assert.Equal(t, []int{}, search("de het"))

	paged := []int{}
	for offset, more := 0, true; more; {
		var prompts []model.PromptEntry
		prompts, offset, more, err = repository.SearchPrompts(ctx, "test", "verslag", vector,
			model.WithLimit(2), model.WithOffset(offset))
		require.NoError(t, err)
		paged = append(paged, ids(prompts)...)
	}
	assert.Equal(t, all, paged)
}

func TestIntegrationQueryMetrics(t *testing.T) {
	ctx := context.Background()
	integrationPool(t)
	recorded := metricstest.New(t)
	pool, err := model.NewPool(ctx, os.Getenv("POTJ_TEST_DSN"))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	repository := model.NewPostgresPromptRepository(pool)

	require.NoError(t, pool.Ping(ctx))
	_, _, _, err = repository.SearchPrompts(ctx, "test", "")
	require.NoError(t, err)
	_, _, _, err = repository.SearchPrompts(ctx, "test", "cake")
	require.NoError(t, err)
	_, _, _, err = repository.SearchPrompts(ctx, "other", "cake",
		model.WithEmbedding(make([]float32, embeddings.Dimensions)))
	require.NoError(t, err)
	_, err = repository.GetPromptByID(ctx, "test", 1)
	require.NoError(t, err)
	// Not finding a prompt is not a database error.
	_, err = repository.GetPromptByID(ctx, "test", 999)
	require.ErrorIs(t, err, model.ErrNotFound)
	_, err = repository.GetPromptByID(ctx, "missing", 1)
	require.Error(t, err)

	const system = ",db.system.name=postgresql"
	assert.Equal(t, map[string]int{
		"db.query.summary=search_prompts" + system:                   3,
		"db.query.summary=get_prompt" + system:                       2,
		"db.query.summary=get_prompt" + system + ",error.type=42P01": 1,
	}, recorded.Counts(t, "db.client.operation.duration"))
}
