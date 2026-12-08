package model_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"promptsonthejob.nl/mcp/internal/model"
)

func TestListTags(t *testing.T) {
	mock := newMock(t)
	repository := model.NewPostgresPromptRepository(mock)
	_, err := repository.ListTags(context.Background(), `x"; drop`)
	assert.Error(t, err)

	mock.ExpectQuery(`FROM "org_leiden"\."prompts_prompt".*FROM visible.*LEFT JOIN "public"\."prompts_tag"`).
		WillReturnRows(mock.NewRows([]string{"key", "title"}).AddRow("wmo", "Wmo"))
	tags, err := repository.ListTags(context.Background(), "leiden")
	require.NoError(t, err)
	assert.Equal(t, []model.Tag{{ID: "wmo", Title: "Wmo"}}, tags)

	mock.ExpectQuery(`FROM visible`).WillReturnError(errors.New("boom"))
	_, err = repository.ListTags(context.Background(), "leiden")
	var dbErr *model.DatabaseError
	assert.ErrorAs(t, err, &dbErr)
}
