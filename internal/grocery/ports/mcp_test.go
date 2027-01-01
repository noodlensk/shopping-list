package ports_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type (
	item  struct{ Name, Result string }
	added struct{ Results []item }
	shown struct {
		Items []struct {
			Name   string
			Bought bool
		}
	}
	marked struct {
		Updated  []string
		NotFound []string `json:"not_found"`
	}
	cleared struct{ Removed []string }
)

func names(n ...string) map[string]any { return map[string]any{"names": n} }

func bought(b bool, n ...string) map[string]any { return map[string]any{"names": n, "bought": b} }

func TestToolsDescribeWhatTheyDo(t *testing.T) {
	t.Parallel()

	w := newWorld(t)

	res, err := w.connect().ListTools(t.Context(), nil)
	require.NoError(t, err)

	got := map[string][2]bool{} // read only, destructive
	for _, tool := range res.Tools {
		got[tool.Name] = [2]bool{tool.Annotations.ReadOnlyHint, tool.Annotations.DestructiveHint != nil && *tool.Annotations.DestructiveHint}
	}

	require.Equal(t, map[string][2]bool{
		"get_list": {true, false}, "add_items": {false, false}, "set_bought": {false, false}, "clear_bought": {false, true},
	}, got)
}

func TestShoppingThroughClaude(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	s := w.connect()

	var list shown
	require.Empty(t, w.call(s, "get_list", nil, &list))
	require.Empty(t, list.Items)
	require.Zero(t, w.changes.Load(), "reading changes nothing")

	var add added
	require.Empty(t, w.call(s, "add_items", names("Молоко", " молоко ", "Хлеб"), &add))
	require.Equal(t, []item{{"Молоко", "added"}, {"Молоко", "already_listed"}, {"Хлеб", "added"}}, add.Results)
	require.EqualValues(t, 2, w.changes.Load())

	var mark marked
	require.Empty(t, w.call(s, "set_bought", bought(true, "МОЛОКО", "кефир"), &mark))
	require.Equal(t, marked{Updated: []string{"МОЛОКО"}, NotFound: []string{"кефир"}}, mark)
	require.EqualValues(t, 3, w.changes.Load())

	require.Empty(t, w.call(s, "get_list", nil, &list))
	require.Len(t, list.Items, 2)
	require.Equal(t, "Хлеб", list.Items[0].Name)
	require.True(t, list.Items[1].Bought)

	require.Empty(t, w.call(s, "add_items", names("молоко"), &add))
	require.Equal(t, []item{{"Молоко", "back_on_list"}}, add.Results)
	require.Empty(t, w.call(s, "set_bought", bought(true, "Хлеб"), &mark))

	var clear cleared
	require.Empty(t, w.call(s, "clear_bought", nil, &clear))
	require.Equal(t, []string{"Хлеб"}, clear.Removed)
	require.EqualValues(t, 6, w.changes.Load())

	require.Empty(t, w.call(s, "clear_bought", nil, &clear))
	require.Empty(t, clear.Removed)
	require.EqualValues(t, 6, w.changes.Load(), "nothing was removed")
}

func TestBadNamesChangeNothing(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	s := w.connect()

	for _, bad := range []map[string]any{names(), names("Молоко", "  "), names("Молоко", strings.Repeat("ё", 40_000))} {
		require.NotEmpty(t, w.call(s, "add_items", bad, nil))
	}

	require.NotEmpty(t, w.call(s, "set_bought", bought(true), nil))

	var list shown
	require.Empty(t, w.call(s, "get_list", nil, &list))
	require.Empty(t, list.Items)
	require.Zero(t, w.changes.Load())
}
