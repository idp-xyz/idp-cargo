package bootstrap

import (
	"fmt"
	"strings"
	"testing"
)

// The review of V2.196, L6: which places a copy has, however many, within the note's 500 characters.
func TestTheHitsOfACopyAreSaidAsRanges(t *testing.T) {
	var all, odd []int
	for i := 1; i <= 1000; i++ {
		all = append(all, i)
		if i%2 == 1 {
			odd = append(odd, i)
		}
	}
	for _, c := range []struct {
		hits []int
		want string
	}{{[]int{3}, "3"}, {[]int{4, 1, 2, 3, 7}, "1-4, 7"}, {all, "1-1000"}, {nil, ""}} {
		if got := hitRanges(c.hits); got != c.want {
			t.Errorf("%d hits: %q, want %q", len(c.hits), got, c.want)
		}
	}
	got := hitRanges(odd)
	named, more, ok := strings.Cut(got, " and ")
	if n := strings.Count(named, ",") + 1; !ok || len(got) > 420 || more != fmt.Sprintf("%d more", len(odd)-n) || n < 80 {
		t.Errorf("500 places apart: %q (%d named)", got, n)
	}
}
