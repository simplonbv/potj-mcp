//go:build integration

// Integration test against a real PostgreSQL. It creates (and drops) the
// schemas org_test, org_other, org_nogrant and the table public.prompts_prompt,
// so only run it against a disposable database:
//
//	POTJ_TEST_DSN=postgresql://postgres:postgres@localhost:5432/postgres \
//	    go test -tags integration ./internal/model/
//
// The tables are a minimal copy of kik-prompts' prompts.Prompt model.
package model_test

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
	updated_at timestamptz NOT NULL DEFAULT now()
)`

func integrationPool(t *testing.T) *pgxpool.Pool {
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
		`DROP SCHEMA IF EXISTS org_test, org_other, org_nogrant CASCADE`,
		`DROP TABLE IF EXISTS public.prompts_prompt`,
		`DROP SEQUENCE IF EXISTS public.prompts_prompt_id_seq`,
		`DO $$ BEGIN CREATE ROLE potj_mcp_test LOGIN PASSWORD 'test'; EXCEPTION WHEN duplicate_object THEN NULL; END $$`,
		`CREATE SEQUENCE public.prompts_prompt_id_seq`,
		`CREATE TABLE public.prompts_prompt ` + integrationTable,
		`CREATE SCHEMA org_test`,
		`CREATE TABLE org_test.prompts_prompt ` + integrationTable,
		`CREATE SCHEMA org_other`,
		`CREATE TABLE org_other.prompts_prompt ` + integrationTable,
		`CREATE SCHEMA org_nogrant`,
		`CREATE TABLE org_nogrant.prompts_prompt ` + integrationTable,
		`GRANT USAGE ON SCHEMA public, org_test, org_other TO potj_mcp_test`,
		`GRANT SELECT ON public.prompts_prompt, org_test.prompts_prompt, org_other.prompts_prompt TO potj_mcp_test`,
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
	insert("org_test", 1, "Hub cake", "published", "hub", false, `["Food"]`, 1)
	insert("org_test", 2, "Hub featured", "published", "hub", true, `[]`, 5)
	insert("public", 3, "Central cake 100%", "published", "all", false, `["food","Baking"]`, 2)
	insert("public", 4, "Central draft cake", "draft", "hub", false, `[]`, 1)
	insert("public", 5, "Central archived cake", "archived", "all", false, `[]`, 1)
	insert("public", 6, "Misplaced hub cake", "published", "hub", false, `[]`, 1)
	insert("org_other", 7, "Other hub cake", "published", "hub", false, `[]`, 1)
	insert("org_nogrant", 8, "No grant cake", "published", "hub", false, `[]`, 1)

	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	cfg.ConnConfig.User = "potj_mcp_test"
	cfg.ConnConfig.Password = "test"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return pool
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
	repository := model.NewPostgresPromptRepository(integrationPool(t))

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
		Category:     "recipe",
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
