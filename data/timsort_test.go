package data

// Replays testdata/data/sort.jsonl: V8's sort order with @msw/data's comparator (recorded
// by scripts/fixtures/data/sort.mjs), inconsistent comparisons included.

import (
	"bufio"
	"os"
	"testing"

	"mock/internal/jsonv"
)

func TestTimSortFixtures(t *testing.T) {
	f, err := os.Open("../testdata/data/sort.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<24)
	n := 0
	for sc.Scan() {
		n++
		raw, err := jsonv.Parse(sc.Text())
		if err != nil {
			t.Fatal(err)
		}
		c := raw.(*Object)
		keys := c.Value("keys").([]any)
		asc := c.Value("direction") == "asc"
		idx := make([]int, len(keys))
		for i := range idx {
			idx[i] = i
		}
		timSort(idx, func(a, b int) int {
			l, r := fromFixture(keys[a]), fromFixture(keys[b])
			if jsLess(r, l) {
				if asc {
					return 1
				}
				return -1
			}
			if jsLess(l, r) {
				if asc {
					return -1
				}
				return 1
			}
			return 0
		})
		want := c.Value("order").([]any)
		for i, w := range want {
			if idx[i] != int(w.(float64)) {
				t.Errorf("case %d (%d keys): order differs at %d: got %v", n, len(keys), i, idx)
				break
			}
		}
	}
	if n == 0 {
		t.Fatal("no cases")
	}
}
