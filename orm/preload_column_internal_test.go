package orm

import (
	"slices"
	"testing"
)

// withColumn adds the matching column to a preload's q.Select only when
// the list doesn't already read it.
func TestWithColumn(t *testing.T) {
	for _, c := range []struct{ in, want []string }{
		{nil, nil},
		{[]string{"*"}, []string{"*"}},
		{[]string{"posts.*"}, []string{"posts.*"}},
		{[]string{"title", "user_id"}, []string{"title", "user_id"}},
		{[]string{"posts.user_id"}, []string{"posts.user_id"}},
		{[]string{"id", "title"}, []string{"id", "title", "posts.user_id"}},
	} {
		if got := withColumn(c.in, "posts", "user_id"); !slices.Equal(got, c.want) {
			t.Errorf("withColumn(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}
