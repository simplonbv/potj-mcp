package model_test

import (
	"context"
	"errors"
	"regexp"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/pashagolub/pgxmock/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"promptsonthejob.nl/mcp/internal/model"
)

func newMock(t *testing.T) pgxmock.PgxPoolIface {
	t.Helper()
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	t.Cleanup(func() {
		assert.NoError(t, mock.ExpectationsWereMet())
		mock.Close()
	})
	return mock
}

func TestHubSchema(t *testing.T) {
	schema, ok := model.HubSchema("den-haag")
	assert.True(t, ok)
	assert.Equal(t, "org_den_haag", schema)
	for _, slug := range []string{"", "Den-Haag", "-x", `x"y`, "a.b", "org_x"} {
		_, ok := model.HubSchema(slug)
		assert.False(t, ok, slug)
	}
}

func TestGetPromptByIDInvalidOrganization(t *testing.T) {
	mock := newMock(t)
	repository := model.NewPostgresPromptRepository(mock)
	prompt, err := repository.GetPromptByID(context.Background(), `x"; drop`, 1)
	assert.Nil(t, prompt)
	assert.Error(t, err)
	assert.NotErrorIs(t, err, model.ErrNotFound)
}

func TestGetPromptByIDNoMatch(t *testing.T) {
	mock := newMock(t)
	mock.ExpectQuery(`FROM "org_leiden"."prompts_prompt" WHERE status = 'published'`).
		WithArgs(1).WillReturnError(pgx.ErrNoRows)

	repository := model.NewPostgresPromptRepository(mock)
	prompt, err := repository.GetPromptByID(context.Background(), "leiden", 1)
	assert.Nil(t, prompt)
	assert.ErrorIs(t, err, model.ErrNotFound)
}

func TestGetPromptByIDDatabaseError(t *testing.T) {
	mock := newMock(t)
	mock.ExpectQuery(`FROM visible`).WithArgs(1).WillReturnError(errors.New("boom"))

	repository := model.NewPostgresPromptRepository(mock)
	_, err := repository.GetPromptByID(context.Background(), "leiden", 1)
	var dbErr *model.DatabaseError
	assert.ErrorAs(t, err, &dbErr)
}

func TestGetPromptByID(t *testing.T) {
	for _, inHub := range []bool{true, false} {
		mock := newMock(t)
		columns := []string{"id", "title", "description", "category", "body", "featured", "in_hub"}
		mock.ExpectQuery(regexp.QuoteMeta(`FROM "org_den_haag"."prompts_prompt" WHERE status = 'published'
	UNION ALL`) + `.*` + regexp.QuoteMeta(`FROM "public"."prompts_prompt" WHERE status = 'published' AND reach = 'all'`) +
			`.*WHERE id = \$1`).
			WithArgs(7).
			WillReturnRows(mock.NewRows(columns).AddRow(7, "Bake a Cake", "Baking", "recipe", "You are a baker", true, inHub))

		repository := model.NewPostgresPromptRepository(mock)
		prompt, err := repository.GetPromptByID(context.Background(), "den-haag", 7)
		require.NoError(t, err)
		require.NotNil(t, prompt)
		want := &model.Prompt{
			PromptEntry: model.PromptEntry{ID: 7, Title: "Bake a Cake", Description: "Baking"},
			Type:        model.PromptTypeUser,
			Category:    "recipe",
			Prompt:      "You are a baker",
			Featured:    true,
		}
		if inHub {
			want.Organization = "den-haag"
		}
		assert.Equal(t, want, prompt)
	}
}

func TestSearchPromptsInvalidOrganization(t *testing.T) {
	mock := newMock(t)
	repository := model.NewPostgresPromptRepository(mock)
	_, _, _, err := repository.SearchPrompts(context.Background(), `x"; drop`, "cake")
	assert.Error(t, err)
}

func TestSearchPromptsDefaults(t *testing.T) {
	mock := newMock(t)
	mock.ExpectQuery(`SELECT id, title, description FROM visible\s+ORDER BY featured DESC, created_at DESC, id DESC\s+LIMIT \$1 OFFSET \$2$`).
		WithArgs(51, 0).
		WillReturnRows(mock.NewRows([]string{"id", "title", "description"}).AddRow(1, "One", "First"))

	repository := model.NewPostgresPromptRepository(mock)
	prompts, next, more, err := repository.SearchPrompts(context.Background(), "leiden", "")
	require.NoError(t, err)
	assert.Equal(t, []model.PromptEntry{{ID: 1, Title: "One", Description: "First"}}, prompts)
	assert.Zero(t, next)
	assert.False(t, more)
}

func TestSearchPromptsFilters(t *testing.T) {
	mock := newMock(t)
	mock.ExpectQuery(regexp.QuoteMeta(`CASE WHEN title ILIKE $1 AND title ILIKE $2 THEN 2
		WHEN (title ILIKE $1 OR description ILIKE $1 OR summary ILIKE $1 OR body ILIKE $1)
		AND (title ILIKE $2 OR description ILIKE $2 OR summary ILIKE $2 OR body ILIKE $2) THEN 1
		ELSE 0 END AS text_match,
	NULL::float8 AS distance FROM visible
), found AS ( SELECT * FROM scored WHERE text_match > 0 )
SELECT id, title, description FROM found
WHERE featured
ORDER BY text_match DESC, distance ASC NULLS LAST, created_at DESC, id DESC
LIMIT $3 OFFSET $4`)).
		WithArgs(`%bake%`, `%100\%\_\\%`, 3, 4).
		WillReturnRows(mock.NewRows([]string{"id", "title", "description"}).
			AddRow(1, "One", "").AddRow(2, "Two", "").AddRow(3, "Three", ""))

	repository := model.NewPostgresPromptRepository(mock)
	prompts, next, more, err := repository.SearchPrompts(context.Background(), "leiden", `  bake 100%_\ `,
		model.WithFeatured(),
		model.WithOffset(4), model.WithLimit(2))
	require.NoError(t, err)
	assert.Len(t, prompts, 2)
	assert.Equal(t, 6, next)
	assert.True(t, more)
}

func TestSearchPromptsEmbedding(t *testing.T) {
	for query, words := range map[string][]any{"de brief": {"%brief%"}, "de het": nil} {
		mock := newMock(t)
		mock.ExpectQuery(`embedding_model = \$\d THEN embedding_vector OPERATOR\(public\.<=>\) \$\d::text::public\.vector END AS distance` +
			`.*WHERE text_match > 0 OR distance <= \$\d::float8 \)`).
			WithArgs(append(words, "clips/e5-small-trm-nl", "[0.5,-1]", 0.47, 51, 0)...).
			WillReturnRows(mock.NewRows([]string{"id", "title", "description"}))
		repository := model.NewPostgresPromptRepository(mock)
		_, _, _, err := repository.SearchPrompts(context.Background(), "leiden", query,
			model.WithEmbedding([]float32{0.5, -1}))
		require.NoError(t, err)
	}
}

func TestSearchPromptsLimitBounds(t *testing.T) {
	mock := newMock(t)
	mock.ExpectQuery(`LIMIT \$1 OFFSET \$2`).WithArgs(501, 0).
		WillReturnRows(mock.NewRows([]string{"id", "title", "description"}))
	repository := model.NewPostgresPromptRepository(mock)
	_, _, _, err := repository.SearchPrompts(context.Background(), "leiden", "",
		model.WithLimit(10000), model.WithOffset(-5))
	require.NoError(t, err)
}

func TestSearchPromptsDatabaseError(t *testing.T) {
	mock := newMock(t)
	mock.ExpectQuery(`FROM visible`).WithArgs(51, 0).
		WillReturnError(errors.New("connection refused"))
	repository := model.NewPostgresPromptRepository(mock)
	_, _, _, err := repository.SearchPrompts(context.Background(), "leiden", "")
	var dbErr *model.DatabaseError
	assert.ErrorAs(t, err, &dbErr)
}

// The type, category and tags are ignored for now.
func TestSearchPromptsIgnoredFilters(t *testing.T) {
	mock := newMock(t)
	mock.ExpectQuery(`SELECT id, title, description FROM visible\s+ORDER BY`).WithArgs(51, 0).
		WillReturnRows(mock.NewRows([]string{"id", "title", "description"}))
	repository := model.NewPostgresPromptRepository(mock)
	_, _, _, err := repository.SearchPrompts(context.Background(), "leiden", "",
		model.WithType(model.PromptTypeSystem), model.WithCategory("reply"), model.WithTags("brief", "klacht"))
	require.NoError(t, err)
}

func TestListCategoriesAndTags(t *testing.T) {
	repository := model.NewPostgresPromptRepository(newMock(t))
	categories, err := repository.ListCategories(context.Background(), "leiden")
	require.NoError(t, err)
	assert.Contains(t, categories, "reply")
	tags, err := repository.ListTags(context.Background(), "leiden")
	require.NoError(t, err)
	assert.Contains(t, tags, "brief")
}
