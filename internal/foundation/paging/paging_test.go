package paging

import (
	"errors"
	"fmt"
	"slices"
	"testing"
)

// The rows a page keeps are found however many it leaves out lie between them; the next page starts after its last row,
// and the last page names none.
func TestCollectPagesThroughRowsLeftOut(t *testing.T) {
	var all []string
	for i := range 40 {
		all = append(all, fmt.Sprintf("R%02d", i))
	}
	asked := 0
	next := func(after string, limit int) ([]string, error) {
		asked++
		from := 0
		if after != "" {
			from = slices.Index(all, after) + 1
		}
		return all[from:min(from+limit, len(all))], nil
	}
	every := func(n int) func(string) (string, bool, error) {
		return func(id string) (string, bool, error) { return id, slices.Index(all, id)%n == 0, nil }
	}
	for _, c := range []struct{ n, limit int }{{1, 7}, {1, 40}, {1, 39}, {1, 41}, {3, 4}, {7, 3}, {13, 1}, {13, 4}, {13, 5}, {39, 1}, {40, 1}, {40, 2}} {
		var want, got []string
		for i := 0; i < len(all); i += c.n {
			want = append(want, all[i])
		}
		for after, pages := "", 0; ; pages++ {
			rows, following, err := Collect(after, c.limit, next, every(c.n))
			if err != nil || len(rows) > c.limit || pages > len(all) {
				t.Fatalf("every %d by %d: %v %v", c.n, c.limit, rows, err)
			}
			got = append(got, rows...)
			if following == "" {
				break
			}
			if len(rows) != c.limit || following != rows[len(rows)-1] {
				t.Fatalf("every %d by %d: %v, then after %q", c.n, c.limit, rows, following)
			}
			after = following
		}
		if !slices.Equal(got, want) {
			t.Fatalf("every %d by %d: %v, want %v", c.n, c.limit, got, want)
		}
	}
	if rows, following, err := Collect("", 5, next, func(id string) (string, bool, error) { return id, false, nil }); err != nil || rows == nil || len(rows) != 0 || following != "" {
		t.Fatalf("nothing kept: %v %q %v", rows, following, err)
	}
	failed := errors.New("failed")
	if _, _, err := Collect("", 5, next, func(string) (string, bool, error) { return "", false, failed }); !errors.Is(err, failed) {
		t.Fatalf("a read failing: %v", err)
	}
	if _, _, err := Collect("", 5, func(string, int) ([]string, error) { return nil, failed }, every(1)); !errors.Is(err, failed) {
		t.Fatalf("a list failing: %v", err)
	}
}
