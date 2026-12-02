package data

// Test helpers: a small Zod-like schema builder (the upstream tests use Zod 4) and
// Vitest-like assertions.

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"testing"

	"mock/internal/jsonv"
)

// zschema is a Zod-like schema.
type zschema struct {
	parse func(v any, path []any, issues *[]Issue) any
	shape []zfield // for objects (extend)
}

type zfield struct {
	name   string
	schema *zschema
}

func (s *zschema) Validate(v any) (any, error) {
	var issues []Issue
	out := s.parse(v, nil, &issues)
	if len(issues) > 0 {
		return nil, &ValidationError{Issues: issues}
	}
	return out, nil
}

func zIssue(issues *[]Issue, path []any, msg string) any {
	*issues = append(*issues, Issue{Message: msg, Path: append([]any(nil), path...)})
	return undefined
}

func zString() *zschema {
	return &zschema{parse: func(v any, path []any, is *[]Issue) any {
		if _, ok := v.(string); !ok {
			return zIssue(is, path, "expected string")
		}
		return v
	}}
}

var emailRe = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)

func zEmail() *zschema {
	return &zschema{parse: func(v any, path []any, is *[]Issue) any {
		s, ok := v.(string)
		if !ok || !emailRe.MatchString(s) {
			return zIssue(is, path, "invalid email")
		}
		return v
	}}
}

func zNumber() *zschema {
	return &zschema{parse: func(v any, path []any, is *[]Issue) any {
		f, ok := v.(float64)
		if !ok || math.IsNaN(f) {
			return zIssue(is, path, "expected number")
		}
		return v
	}}
}

func zBool() *zschema {
	return &zschema{parse: func(v any, path []any, is *[]Issue) any {
		if _, ok := v.(bool); !ok {
			return zIssue(is, path, "expected boolean")
		}
		return v
	}}
}

func zAny() *zschema {
	return &zschema{parse: func(v any, _ []any, _ *[]Issue) any { return v }}
}

func zf(name string, s *zschema) zfield { return zfield{name, s} }

func zObject(fields ...zfield) *zschema {
	s := &zschema{shape: fields}
	s.parse = func(v any, path []any, is *[]Issue) any {
		o, ok := v.(*Object)
		if !ok {
			return zIssue(is, path, "expected object")
		}
		out := &Object{}
		for _, f := range s.shape {
			raw, present := o.Get(f.name)
			if !present {
				raw = undefined
			}
			r := f.schema.parse(raw, append(path, f.name), is)
			if isUndefined(r) && (!present || isUndefined(raw)) {
				if present {
					out.Set(f.name, undefined)
				}
				continue
			}
			out.Set(f.name, r)
		}
		return out
	}
	return s
}

func (s *zschema) extend(fields ...zfield) *zschema {
	shape := append([]zfield(nil), s.shape...)
outer:
	for _, f := range fields {
		for i, g := range shape {
			if g.name == f.name {
				shape[i] = f
				continue outer
			}
		}
		shape = append(shape, f)
	}
	return zObject(shape...)
}

func (s *zschema) optional() *zschema {
	return &zschema{shape: s.shape, parse: func(v any, path []any, is *[]Issue) any {
		if isUndefined(v) {
			return undefined
		}
		return s.parse(v, path, is)
	}}
}

func (s *zschema) nullable() *zschema {
	return &zschema{shape: s.shape, parse: func(v any, path []any, is *[]Issue) any {
		if v == nil {
			return nil
		}
		return s.parse(v, path, is)
	}}
}

func (s *zschema) withDefault(def any) *zschema {
	return &zschema{shape: s.shape, parse: func(v any, path []any, is *[]Issue) any {
		if isUndefined(v) {
			return normalize(def)
		}
		return s.parse(v, path, is)
	}}
}

func zArray(item *zschema) *zschema {
	return &zschema{parse: func(v any, path []any, is *[]Issue) any {
		arr, ok := v.([]any)
		if !ok {
			return zIssue(is, path, "expected array")
		}
		out := make([]any, len(arr))
		for i, e := range arr {
			out[i] = item.parse(e, append(path, i), is)
		}
		return out
	}}
}

func (s *zschema) transform(fn func(v any) any) *zschema {
	return &zschema{parse: func(v any, path []any, is *[]Issue) any {
		n := len(*is)
		out := s.parse(v, path, is)
		if len(*is) > n {
			return out
		}
		return fn(out)
	}}
}

func zUnion(options ...*zschema) *zschema {
	return &zschema{parse: func(v any, path []any, is *[]Issue) any {
		for _, o := range options {
			var tmp []Issue
			out := o.parse(v, path, &tmp)
			if len(tmp) == 0 {
				return out
			}
		}
		return zIssue(is, path, "invalid union")
	}}
}

// lazy defers building a schema (z.lazy, for recursive schemas).
func zLazy(build func() *zschema) *zschema {
	var s *zschema
	return &zschema{parse: func(v any, path []any, is *[]Issue) any {
		if s == nil {
			s = build()
		}
		return s.parse(v, path, is)
	}}
}

// plainOf turns records, record lists and Go values into plain values.
func plainOf(v any) any {
	switch x := v.(type) {
	case *Record:
		if x == nil {
			return undefined
		}
		return x.Value()
	case []*Record:
		out := make([]any, len(x))
		for i, r := range x {
			out[i] = plainOf(r)
		}
		return out
	}
	return plainValue(normalize(v))
}

func liveOf(v any) any {
	switch x := v.(type) {
	case *Record:
		if x == nil {
			return undefined
		}
		return x
	case []*Record:
		out := make([]any, len(x))
		for i, r := range x {
			out[i] = liveOf(r)
		}
		return out
	}
	return normalize(v)
}

// graphEqual is toEqual over live values (relations resolved), tolerating cycles.
func graphEqual(a, b any, seen map[[2]any]bool) bool {
	if rel, ok := a.(*Relation); ok {
		a = rel.get()
	}
	if rel, ok := b.(*Relation); ok {
		b = rel.get()
	}
	ia, aArr := arrayItems(a)
	ib, bArr := arrayItems(b)
	if aArr || bArr {
		if !aArr || !bArr || len(ia) != len(ib) {
			return false
		}
		for i := range ia {
			if !graphEqual(ia[i], ib[i], seen) {
				return false
			}
		}
		return true
	}
	if isPlainObject(a) || isPlainObject(b) {
		if !isPlainObject(a) || !isPlainObject(b) {
			return false
		}
		if ra, ok := a.(*Record); ok {
			if rb, ok := b.(*Record); ok && ra == rb {
				return true
			}
		}
		pair := [2]any{a, b}
		if seen[pair] {
			return true
		}
		seen[pair] = true
		keys := map[string]bool{}
		for _, k := range ownKeys(a) {
			keys[k] = true
		}
		for _, k := range ownKeys(b) {
			keys[k] = true
		}
		for k := range keys {
			x, _ := prop(a, k)
			y, _ := prop(b, k)
			if !graphEqual(x, y, seen) {
				return false
			}
		}
		return true
	}
	return jsonv.Equal(a, b)
}

// toEqual is Vitest's toEqual: deep equality that ignores undefined properties.
func toEqual(a, b any) bool {
	switch x := a.(type) {
	case *Object:
		y, ok := b.(*Object)
		if !ok {
			return false
		}
		keys := map[string]bool{}
		for _, k := range x.Keys() {
			keys[k] = true
		}
		for _, k := range y.Keys() {
			keys[k] = true
		}
		for k := range keys {
			xv, _ := x.Get(k)
			yv, _ := y.Get(k)
			if xv == nil && !x.Has(k) {
				xv = undefined
			}
			if yv == nil && !y.Has(k) {
				yv = undefined
			}
			if !toEqual(xv, yv) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !toEqual(x[i], y[i]) {
				return false
			}
		}
		return true
	}
	return jsonv.Equal(a, b)
}

func show(v any) string {
	if isUndefined(v) {
		return "undefined"
	}
	s, ok := jsonv.Stringify(v)
	if !ok {
		return fmt.Sprint(v)
	}
	return s
}

func expectEqual(t *testing.T, got, want any, msg ...string) {
	t.Helper()
	if !graphEqual(liveOf(got), liveOf(want), map[[2]any]bool{}) {
		g, w := plainOf(got), plainOf(want)
		t.Errorf("%s\n got: %s\nwant: %s", strings.Join(msg, " "), show(g), show(w))
	}
}

func expectUndefined(t *testing.T, got any) {
	t.Helper()
	switch x := got.(type) {
	case *Record:
		if x != nil {
			t.Errorf("expected undefined, got %s", x)
		}
	case nil, Undefined:
	default:
		t.Errorf("expected undefined, got %s", show(plainOf(got)))
	}
}

func expectError(t *testing.T, err error, message string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error %q, got none", message)
	}
	if !strings.Contains(err.Error(), message) {
		t.Errorf("error %q does not contain %q", err.Error(), message)
	}
}

func check[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func create(t *testing.T, c *Collection, v any) *Record {
	t.Helper()
	r, err := c.Create(v)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func createMany(t *testing.T, c *Collection, n int, f func(i int) any) []*Record {
	t.Helper()
	r, err := c.CreateMany(n, f)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func first(t *testing.T, c *Collection, q *Query, opts ...Option) *Record {
	t.Helper()
	r, err := c.FindFirst(q, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func many(t *testing.T, c *Collection, q *Query, opts ...Option) []*Record {
	t.Helper()
	r, err := c.FindMany(q, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func update(t *testing.T, c *Collection, target any, fn UpdateFunc, opts ...Option) *Record {
	t.Helper()
	r, err := c.Update(target, fn, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func updateMany(t *testing.T, c *Collection, q *Query, fn UpdateFunc, opts ...Option) []*Record {
	t.Helper()
	r, err := c.UpdateMany(q, fn, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

type M = map[string]any
type A = []any

// field reads a record's (or object's) property for predicates.
func field(v any, path string) any {
	out, ok := getPath(v, ParsePath(path))
	if !ok {
		return undefined
	}
	return out
}

func num(v any) float64 {
	f, _ := v.(float64)
	return f
}

func eachRecord(fn func(r *Record) bool) func(*Record) bool { return fn }
