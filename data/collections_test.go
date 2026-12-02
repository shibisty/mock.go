package data

// Replays testdata/data/collections.jsonl: random scenarios run with @msw/data (recorded
// by scripts/fixtures/data/collections.mjs). Every step must give the same result, error,
// hook events and records.

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"mock/internal/jsonv"
)

func zodFromSpec(spec any, schemas []*zschema) *zschema {
	if s, ok := spec.(string); ok {
		switch s {
		case "string":
			return zString()
		case "number":
			return zNumber()
		case "boolean":
			return zBool()
		case "email":
			return zEmail()
		}
		panic(s)
	}
	arr := spec.([]any)
	arg := arr[1]
	switch arr[0] {
	case "object":
		var fields []zfield
		for _, f := range arg.([]any) {
			pair := f.([]any)
			fields = append(fields, zf(pair[0].(string), zodFromSpec(pair[1], schemas)))
		}
		return zObject(fields...)
	case "array":
		return zArray(zodFromSpec(arg, schemas))
	case "optional":
		return zodFromSpec(arg, schemas).optional()
	case "nullable":
		return zodFromSpec(arg, schemas).nullable()
	case "schema":
		i := int(arg.(float64))
		return zLazy(func() *zschema { return schemas[i] })
	case "union":
		var opts []*zschema
		for _, o := range arg.([]any) {
			opts = append(opts, zodFromSpec(o, schemas))
		}
		return zUnion(opts...)
	}
	panic(arr[0])
}

type scenario struct {
	collections []*Collection
	labels      map[string]string // primary key -> label
	latest      map[string]*Record
	counters    []int
	events      []any
}

func (s *scenario) label(r *Record) string {
	if l, ok := s.labels[r.key]; ok {
		return l
	}
	return "?"
}

func (s *scenario) snap(v any, stack []string, depth int) any {
	if rel, ok := v.(*Relation); ok {
		v = rel.get()
	}
	switch v.(type) {
	case Undefined:
		return jsonv.FromPairs(jsonv.Pair{Key: "$u", Value: 1.0})
	case nil, bool, float64, string:
		return v
	}
	if depth > 5 {
		return jsonv.FromPairs(jsonv.Pair{Key: "$d", Value: 1.0})
	}
	switch x := v.(type) {
	case *Record:
		label := s.label(x)
		for _, k := range stack {
			if k == x.key {
				return jsonv.FromPairs(jsonv.Pair{Key: "$r", Value: label})
			}
		}
		if depth > 3 {
			return jsonv.FromPairs(jsonv.Pair{Key: "$r", Value: label})
		}
		stack = append(append([]string(nil), stack...), x.key)
		o := jsonv.FromPairs(jsonv.Pair{Key: "$r", Value: label})
		if items, ok := x.value.([]any); ok {
			out := []any{}
			for _, e := range items {
				out = append(out, s.snap(e, stack, depth+1))
			}
			o.Set("$items", out)
			return o
		}
		for _, k := range ownKeys(x) {
			e, _ := prop(x, k)
			o.Set(k, s.snap(e, stack, depth+1))
		}
		return o
	case []any:
		out := []any{}
		for _, e := range x {
			out = append(out, s.snap(e, stack, depth+1))
		}
		return out
	case *Object:
		o := &Object{}
		for _, k := range x.Keys() {
			e, _ := prop(x, k)
			o.Set(k, s.snap(e, stack, depth+1))
		}
		return o
	}
	return fmt.Sprint(v)
}

func (s *scenario) resolve(v any) any {
	switch x := v.(type) {
	case []any:
		out := []any{}
		for _, e := range x {
			out = append(out, s.resolve(e))
		}
		return out
	case *Object:
		if l, ok := x.Get("$ref"); ok {
			label := l.(string)
			for pk, lab := range s.labels {
				if lab != label {
					continue
				}
				for _, c := range s.collections {
					for _, r := range c.records {
						if r.key == pk {
							return r
						}
					}
				}
			}
			if r := s.latest[label]; r != nil {
				return r
			}
			return undefined
		}
		o := &Object{}
		for _, k := range x.Keys() {
			o.Set(k, s.resolve(x.Value(k)))
		}
		return o
	}
	return v
}

func condOf(v any) any {
	if o, ok := v.(*Object); ok {
		c := &Object{}
		for _, k := range o.Keys() {
			c.Set(k, condOf(o.Value(k)))
		}
		return c
	}
	return v
}

func queryOf(v any) *Query {
	if v == nil {
		return nil
	}
	return Where(condOf(v))
}

func (s *scenario) options(v any) []Option {
	o, _ := v.(*Object)
	var out []Option
	if o == nil {
		return out
	}
	for _, k := range o.Keys() {
		switch val := o.Value(k); k {
		case "take":
			out = append(out, Take(int(val.(float64))))
		case "skip":
			out = append(out, Skip(int(val.(float64))))
		case "strict":
			if val == true {
				out = append(out, Strict())
			}
		case "orderBy":
			for _, c := range val.([]any) {
				pair := c.([]any)
				out = append(out, OrderBy(pair[0].(string), SortDirection(pair[1].(string))))
			}
		case "cursor":
			if r, ok := s.resolve(jsonv.FromPairs(jsonv.Pair{Key: "$ref", Value: val})).(*Record); ok {
				out = append(out, Cursor(r))
			}
		}
	}
	return out
}

func (s *scenario) runOps(d *Draft, ops []any) {
	for _, raw := range ops {
		op := raw.([]any)
		p := fixturePath(op[1].([]any))
		args := s.resolve(op[2:]).([]any)
		switch op[0] {
		case "set":
			d.SetPath(p, args[0])
		case "push":
			d.PushPath(p, args...)
		case "splice":
			d.SplicePath(p, int(args[0].(float64)), int(args[1].(float64)), args[2:]...)
		}
	}
}

func errorType(err error) string {
	var (
		oe *OperationError
		re *RelationError
		ie *InvariantError
		te *TypeError
		ge *RangeError
		ee *Error
	)
	switch {
	case errors.As(err, &oe):
		return "OperationError"
	case errors.As(err, &re):
		return "RelationError"
	case errors.As(err, &ie):
		return "InvariantError"
	case errors.As(err, &te):
		return "TypeError"
	case errors.As(err, &ge):
		return "RangeError"
	case errors.As(err, &ee):
		return "Error"
	}
	return fmt.Sprintf("%T", err)
}

func errorCode(err error) any {
	var oe *OperationError
	var re *RelationError
	if errors.As(err, &oe) {
		return string(oe.Code)
	}
	if errors.As(err, &re) {
		return string(re.Code)
	}
	return nil
}

func TestCollectionScenarios(t *testing.T) {
	f, err := os.Open("../testdata/data/collections.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<26)
	n, steps := 0, 0
	for sc.Scan() {
		n++
		raw, err := jsonv.Parse(sc.Text())
		if err != nil {
			t.Fatal(err)
		}
		c := raw.(*Object)
		name := fmt.Sprintf("%d-%s", n, c.Value("template"))
		steps += len(c.Value("steps").([]any))
		t.Run(name, func(t *testing.T) { replayScenario(t, c) })
	}
	if n == 0 {
		t.Fatal("no scenarios")
	}
	t.Logf("%d scenarios, %d steps", n, steps)
}

func replayScenario(t *testing.T, c *Object) {
	specs := c.Value("schemas").([]any)
	schemas := make([]*zschema, len(specs))
	for i, spec := range specs {
		schemas[i] = zodFromSpec(spec, schemas)
	}
	s := &scenario{labels: map[string]string{}, latest: map[string]*Record{}, counters: make([]int, len(specs))}
	for i := range schemas {
		ci := i
		coll := NewCollection(schemas[i])
		coll.Hooks.OnCreate(func(e *CreateEvent) {
			label := fmt.Sprintf("%d:%d", ci, s.counters[ci])
			s.counters[ci]++
			s.labels[e.Record.key] = label
			s.events = append(s.events, []any{"create", float64(ci), label})
		})
		coll.Hooks.OnUpdate(func(e *UpdateEvent) {
			path := make([]any, len(e.Path))
			for i, k := range e.Path {
				if n, ok := k.(int); ok {
					path[i] = float64(n)
				} else {
					path[i] = k
				}
			}
			s.events = append(s.events, []any{"update", float64(ci), path, s.snap(e.PrevValue, nil, 0), s.snap(e.NextValue, nil, 0),
				s.snap(e.PrevRecord, nil, 2), s.snap(e.NextRecord, nil, 2)})
		})
		coll.Hooks.OnDelete(func(e *DeleteEvent) {
			s.events = append(s.events, []any{"delete", float64(ci), s.label(e.DeletedRecord)})
		})
		s.collections = append(s.collections, coll)
	}
	for _, rel := range c.Value("relations").([]any) {
		pair := rel.([]any)
		owner := s.collections[int(pair[0].(float64))]
		var defs []RelationDef
		for _, d := range pair[1].([]any) {
			def := d.([]any)
			var foreign []*Collection
			for _, fi := range def[2].([]any) {
				foreign = append(foreign, s.collections[int(fi.(float64))])
			}
			var opts []RelationOption
			o := def[3].(*Object)
			if o.Value("unique") == true {
				opts = append(opts, Unique())
			}
			if v, ok := o.Value("role").(string); ok {
				opts = append(opts, Role(v))
			}
			if v, ok := o.Value("onDelete").(string); ok && v == "cascade" {
				opts = append(opts, OnDeleteCascade())
			}
			if def[1] == "one" {
				defs = append(defs, One(def[0].(string), foreign, opts...))
			} else {
				defs = append(defs, Many(def[0].(string), foreign, opts...))
			}
		}
		ok(t, owner.DefineRelations(defs...))
	}

	for i, rawStep := range c.Value("steps").([]any) {
		pair := rawStep.([]any)
		step := pair[0].([]any)
		want := pair[1].(*Object)
		coll := s.collections[int(step[1].(float64))]
		s.events = nil
		var result any = undefined
		var opErr error
		target := func(v any) any {
			if o, ok := v.(*Object); ok && o.Has("$ref") {
				return s.resolve(o)
			}
			if v == nil {
				return NewQuery(func(any) bool { return true })
			}
			return queryOf(v)
		}
		all := func(q *Query) *Query {
			if q == nil {
				return NewQuery(func(any) bool { return true })
			}
			return q
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					var err error
					catch(&err)
					_ = err
					opErr = fmt.Errorf("panic: %v", r)
				}
			}()
			switch step[0] {
			case "create":
				var r *Record
				r, opErr = coll.Create(s.resolve(step[2]))
				if opErr == nil {
					result = r
				}
			case "update":
				tg := target(step[2])
				if u, ok := tg.(Undefined); ok {
					tg = u
				}
				var r *Record
				r, opErr = coll.Update(tg, func(d *Draft) { s.runOps(d, step[3].([]any)) }, s.options(step[4])...)
				if opErr == nil {
					result = recordResult(r)
				}
			case "updateMany":
				var rs []*Record
				rs, opErr = coll.UpdateMany(all(queryOf(step[2])), func(d *Draft) { s.runOps(d, step[3].([]any)) }, s.options(step[4])...)
				if opErr == nil {
					result = rs
				}
			case "delete":
				var r *Record
				r, opErr = coll.Delete(target(step[2]), s.options(step[3])...)
				if opErr == nil {
					result = recordResult(r)
				}
			case "deleteMany":
				var rs []*Record
				rs, opErr = coll.DeleteMany(all(queryOf(step[2])), s.options(step[3])...)
				if opErr == nil {
					result = rs
				}
			case "findFirst":
				var r *Record
				r, opErr = coll.FindFirst(queryOf(step[2]), s.options(step[3])...)
				if opErr == nil {
					result = recordResult(r)
				}
			case "findMany":
				var rs []*Record
				rs, opErr = coll.FindMany(queryOf(step[2]), s.options(step[3])...)
				if opErr == nil {
					result = rs
				}
			case "clear":
				opErr = coll.Clear()
			}
		}()
		switch x := result.(type) {
		case *Record:
			s.latest[s.label(x)] = x
		case []*Record:
			out := []any{}
			for _, r := range x {
				s.latest[s.label(r)] = r
				out = append(out, r)
			}
			result = out
		}

		fail := func(what, got, want string) {
			t.Errorf("step %d %s: %s\n got: %s\nwant: %s", i, stepString(step), what, got, want)
		}
		if we, has := want.Get("error"); has {
			e := we.(*Object)
			if opErr == nil {
				fail("error", "none", show(e))
			} else {
				gotType, wantType := errorType(opErr), e.Value("type").(string)
				if gotType != wantType {
					fail("error type", gotType+" "+opErr.Error(), wantType+" "+e.Value("message").(string))
				} else if gotType != "TypeError" && gotType != "RangeError" && opErr.Error() != e.Value("message") {
					fail("error message", opErr.Error(), e.Value("message").(string))
				} else if code, has := e.Get("code"); has && errorCode(opErr) != code {
					fail("error code", fmt.Sprint(errorCode(opErr)), fmt.Sprint(code))
				}
			}
		} else {
			if opErr != nil {
				fail("error", opErr.Error(), "none")
			} else if got, w := show(s.snap(result, nil, 0)), show(want.Value("result")); got != w {
				fail("result", got, w)
			}
		}
		if got, w := show(s.events), show(want.Value("events")); got != w && !(len(s.events) == 0 && w == "[]") {
			fail("events", got, w)
		}
		state := []any{}
		for _, coll := range s.collections {
			recs := []any{}
			for _, r := range coll.records {
				recs = append(recs, s.snap(r, nil, 0))
			}
			state = append(state, recs)
		}
		if got, w := show(state), show(want.Value("state")); got != w {
			fail("state", got, w)
			return
		}
	}
}

func recordResult(r *Record) any {
	if r == nil {
		return undefined
	}
	return r
}

func stepString(step []any) string {
	s := show(step)
	if len(s) > 300 {
		s = s[:300] + "..."
	}
	return strings.ReplaceAll(s, "\n", " ")
}
