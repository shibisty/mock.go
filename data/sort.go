package data

import (
	"math"
	"time"
	"unicode/utf16"

	"mock/internal/jsonv"
)

// SortDirection is "asc" or "desc".
type SortDirection string

// Sort directions.
const (
	Asc  SortDirection = "asc"
	Desc SortDirection = "desc"
)

type sortCriterion struct {
	path []any
	dir  SortDirection
}

// sortResults is the sort util: a stable sort by the criteria in order.
func sortResults(criteria []sortCriterion, records []*Record) {
	if len(criteria) == 0 {
		return
	}
	timSort(records, func(a, b *Record) int { return compareRecords(criteria, a, b) })
}

func compareRecords(criteria []sortCriterion, left, right *Record) int {
	for _, c := range criteria {
		l, _ := getPath(left, c.path)
		r, _ := getPath(right, c.path)
		if jsLess(r, l) {
			if c.dir == Asc {
				return 1
			}
			return -1
		}
		if jsLess(l, r) {
			if c.dir == Asc {
				return -1
			}
			return 1
		}
	}
	return 0
}

// jsLess is JavaScript's a < b on primitives.
func jsLess(a, b any) bool {
	a, b = toPrimitive(a), toPrimitive(b)
	if as, ok := a.(string); ok {
		if bs, ok := b.(string); ok {
			return lessUTF16(as, bs)
		}
	}
	x, y := jsonv.ToNumber(a), jsonv.ToNumber(b)
	if math.IsNaN(x) || math.IsNaN(y) {
		return false
	}
	return x < y
}

func toPrimitive(v any) any {
	if t, ok := v.(time.Time); ok {
		return float64(t.UnixMilli())
	}
	switch v.(type) {
	case *Object, *Record:
		return "[object Object]"
	case []any:
		return jsString(plainValue(v))
	}
	return v
}

func lessUTF16(a, b string) bool {
	x, y := utf16.Encode([]rune(a)), utf16.Encode([]rune(b))
	for i := 0; i < len(x) && i < len(y); i++ {
		if x[i] != y[i] {
			return x[i] < y[i]
		}
	}
	return len(x) < len(y)
}
