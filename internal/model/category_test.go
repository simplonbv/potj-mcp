package model_test

import (
	"context"
	"errors"
	"regexp"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"promptsonthejob.nl/mcp/internal/model"
)

func TestListCategories(t *testing.T) {
	const query = `SELECT tips->'categories' FROM "public"."prompts_setting" WHERE hub = ''`
	for name, tc := range map[string]struct {
		stored []byte
		want   []model.Category
	}{
		"not set": {nil, nil},
		"empty":   {[]byte(`[]`), []model.Category{}},
		"names": {
			[]byte(`[{"key": "reply", "icon": "reply", "names": {"en": "Reply", "nl": "Antwoord"}},
				{"key": "ideas", "names": {"en": "Ideas"}}, {"key": "other", "names": {}}]`),
			[]model.Category{{ID: "reply", Title: "Antwoord"}, {ID: "ideas", Title: "ideas"}, {ID: "other", Title: "other"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			mock := newMock(t)
			mock.ExpectQuery(regexp.QuoteMeta(query)).
				WillReturnRows(mock.NewRows([]string{"categories"}).AddRow(tc.stored))
			categories, err := model.NewPostgresPromptRepository(mock).ListCategories(context.Background(), "leiden")
			require.NoError(t, err)
			assert.Equal(t, tc.want, categories)
		})
	}

	mock := newMock(t)
	repository := model.NewPostgresPromptRepository(mock)
	mock.ExpectQuery(regexp.QuoteMeta(query)).WillReturnError(pgx.ErrNoRows)
	categories, err := repository.ListCategories(context.Background(), "leiden")
	require.NoError(t, err)
	assert.Empty(t, categories)

	mock.ExpectQuery(regexp.QuoteMeta(query)).WillReturnError(errors.New("boom"))
	_, err = repository.ListCategories(context.Background(), "leiden")
	var dbErr *model.DatabaseError
	assert.ErrorAs(t, err, &dbErr)
}
