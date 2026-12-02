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

const hubCheck = `SELECT EXISTS \(\s*SELECT 1 FROM pg_catalog.pg_class`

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

func expectHub(mock pgxmock.PgxPoolIface, schema string, exists bool) {
	mock.ExpectQuery(hubCheck).WithArgs(schema, "prompts_prompt").
		WillReturnRows(mock.NewRows([]string{"exists"}).AddRow(exists))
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
	assert.ErrorIs(t, err, model.ErrNotFound)
}

func TestGetPromptByIDUnknownSchema(t *testing.T) {
	mock := newMock(t)
	expectHub(mock, "org_nowhere", false)
	repository := model.NewPostgresPromptRepository(mock)
	prompt, err := repository.GetPromptByID(context.Background(), "nowhere", 1)
	assert.Nil(t, prompt)
	assert.ErrorIs(t, err, model.ErrNotFound)
}

func TestGetPromptByIDNoMatch(t *testing.T) {
	mock := newMock(t)
	expectHub(mock, "org_leiden", true)
	mock.ExpectQuery(`FROM "org_leiden"."prompts_prompt" WHERE status = 'published'`).
		WithArgs(1).WillReturnError(pgx.ErrNoRows)

	repository := model.NewPostgresPromptRepository(mock)
	prompt, err := repository.GetPromptByID(context.Background(), "leiden", 1)
	assert.Nil(t, prompt)
	assert.ErrorIs(t, err, model.ErrNotFound)
}

func TestGetPromptByIDDatabaseError(t *testing.T) {
	mock := newMock(t)
	expectHub(mock, "org_leiden", true)
	mock.ExpectQuery(`FROM visible`).WithArgs(1).WillReturnError(errors.New("boom"))

	repository := model.NewPostgresPromptRepository(mock)
	_, err := repository.GetPromptByID(context.Background(), "leiden", 1)
	var dbErr *model.DatabaseError
	assert.ErrorAs(t, err, &dbErr)
}

func TestGetPromptByID(t *testing.T) {
	for _, inHub := range []bool{true, false} {
		mock := newMock(t)
		expectHub(mock, "org_den_haag", true)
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

func TestSearchPromptsUnknownSchema(t *testing.T) {
	mock := newMock(t)
	expectHub(mock, "org_nowhere", false)
	repository := model.NewPostgresPromptRepository(mock)
	prompts, next, more, err := repository.SearchPrompts(context.Background(), "nowhere", "cake")
	assert.NoError(t, err)
	assert.Empty(t, prompts)
	assert.Zero(t, next)
	assert.False(t, more)
}

func TestSearchPromptsDefaults(t *testing.T) {
	mock := newMock(t)
	expectHub(mock, "org_leiden", true)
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
	expectHub(mock, "org_leiden", true)
	mock.ExpectQuery(regexp.QuoteMeta(`WHERE (title ILIKE $1 OR description ILIKE $1 OR summary ILIKE $1 OR body ILIKE $1)
	AND (title ILIKE $2 OR description ILIKE $2 OR summary ILIKE $2 OR body ILIKE $2)
	AND category = ANY($3::text[])
	AND EXISTS (SELECT 1 FROM jsonb_array_elements_text(`)+`.*`+regexp.QuoteMeta(`WHERE lower(t.tag) = ANY($4::text[]))
	AND featured
ORDER BY featured DESC, created_at DESC, id DESC
LIMIT $5 OFFSET $6`)).
		WithArgs(`%bake%`, `%100\%\_\\%`, []string{"recipe"}, []string{"food"}, 3, 4).
		WillReturnRows(mock.NewRows([]string{"id", "title", "description"}).
			AddRow(1, "One", "").AddRow(2, "Two", "").AddRow(3, "Three", ""))

	repository := model.NewPostgresPromptRepository(mock)
	prompts, next, more, err := repository.SearchPrompts(context.Background(), "leiden", `  bake 100%_\ `,
		model.WithCategories("recipe", " "), model.WithTags("Food"), model.WithFeatured(),
		model.WithOffset(4), model.WithLimit(2))
	require.NoError(t, err)
	assert.Len(t, prompts, 2)
	assert.Equal(t, 6, next)
	assert.True(t, more)
}

func TestSearchPromptsLimitBounds(t *testing.T) {
	mock := newMock(t)
	expectHub(mock, "org_leiden", true)
	mock.ExpectQuery(`LIMIT \$1 OFFSET \$2`).WithArgs(501, 0).
		WillReturnRows(mock.NewRows([]string{"id", "title", "description"}))
	repository := model.NewPostgresPromptRepository(mock)
	_, _, _, err := repository.SearchPrompts(context.Background(), "leiden", "",
		model.WithLimit(10000), model.WithOffset(-5))
	require.NoError(t, err)
}

func TestSearchPromptsDatabaseError(t *testing.T) {
	mock := newMock(t)
	mock.ExpectQuery(hubCheck).WithArgs("org_leiden", "prompts_prompt").
		WillReturnError(errors.New("connection refused"))
	repository := model.NewPostgresPromptRepository(mock)
	_, _, _, err := repository.SearchPrompts(context.Background(), "leiden", "")
	var dbErr *model.DatabaseError
	assert.ErrorAs(t, err, &dbErr)
}
