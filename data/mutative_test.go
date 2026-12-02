package data

// Replays testdata/data/mutative.jsonl: mutative's patches for random draft changes
// (recorded by scripts/fixtures/data/mutative.mjs).

import (
	"bufio"
	"fmt"
	"os"
	"testing"

	"mock/internal/jsonv"
)

// fromFixture turns {"$undefined": true} back into undefined.
func fromFixture(v any) any {
	switch x := v.(type) {
	case *Object:
		if x.Len() == 1 && x.Value("$undefined") == true {
			return undefined
		}
		o := &Object{}
		for _, k := range x.Keys() {
			o.Set(k, fromFixture(x.Value(k)))
		}
		return o
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = fromFixture(e)
		}
		return out
	}
	return v
}

// toFixture is the recorder's JSON form of a value.
func toFixture(v any) any {
	switch x := v.(type) {
	case Undefined:
		return jsonv.FromPairs(jsonv.Pair{Key: "$undefined", Value: true})
	case *Object:
		o := &Object{}
		for _, k := range x.Keys() {
			o.Set(k, toFixture(x.Value(k)))
		}
		return o
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = toFixture(e)
		}
		return out
	}
	return v
}

func fixturePath(p []any) []any {
	out := make([]any, len(p))
	for i, k := range p {
		if f, ok := k.(float64); ok {
			out[i] = int(f)
		} else {
			out[i] = k
		}
	}
	return out
}

func patchesJSON(ps []Patch) string {
	out := []any{}
	for _, p := range ps {
		o := jsonv.FromPairs(jsonv.Pair{Key: "op", Value: p.Op})
		path := make([]any, len(p.Path))
		for i, k := range p.Path {
			if n, ok := k.(int); ok {
				path[i] = float64(n)
			} else {
				path[i] = k
			}
		}
		o.Set("path", path)
		if p.Op != "remove" {
			o.Set("value", toFixture(plainValue(p.Value)))
		}
		out = append(out, o)
	}
	s, _ := jsonv.Stringify(out)
	return s
}

func stringifyFixture(v any) string {
	s, _ := jsonv.Stringify(toFixture(v))
	return s
}

func TestMutativeFixtures(t *testing.T) {
	f, err := os.Open("../testdata/data/mutative.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<24)
	n := 0
	for sc.Scan() {
		n++
		rec, err := jsonv.Parse(sc.Text())
		if err != nil {
			t.Fatal(err)
		}
		c := rec.(*Object)
		base := fromFixture(c.Value("base"))
		ops := c.Value("ops").([]any)
		state, patches, inverse := produce(normalize(base), func(d *Draft) {
			for _, raw := range ops {
				op := raw.([]any)
				p := fixturePath(op[1].([]any))
				switch op[0] {
				case "set":
					d.SetPath(p, fromFixture(op[2]))
				case "delete":
					d.DeletePath(p)
				case "push":
					items := make([]any, len(op)-2)
					for i, item := range op[2:] {
						items[i] = fromFixture(item)
					}
					d.PushPath(p, items...)
				case "splice":
					items := make([]any, len(op)-4)
					for i, item := range op[4:] {
						items[i] = fromFixture(item)
					}
					d.SplicePath(p, int(op[2].(float64)), int(op[3].(float64)), items...)
				}
			}
		})
		gotState := stringifyFixture(plainValue(state))
		wantState, _ := jsonv.Stringify(c.Value("state"))
		gotPatches := patchesJSON(patches)
		wantPatches, _ := jsonv.Stringify(c.Value("patches"))
		gotInverse := patchesJSON(inverse)
		wantInverse, _ := jsonv.Stringify(c.Value("inverse"))
		var restored string
		func() {
			defer func() {
				if r := recover(); r != nil {
					restored = fmt.Sprint("panic: ", r)
				}
			}()
			restored = stringifyFixture(plainValue(applyPatches(state, inverse)))
		}()
		wantRestored, _ := jsonv.Stringify(c.Value("restored"))
		if gotState != wantState || gotPatches != wantPatches || gotInverse != wantInverse || restored != wantRestored {
			t.Errorf("case %d: %s\nstate    %s\n    want %s\npatches  %s\n    want %s\ninverse  %s\n    want %s\nrestored %s\n    want %s",
				n, sc.Text()[:min(len(sc.Text()), 300)], gotState, wantState, gotPatches, wantPatches, gotInverse, wantInverse, restored, wantRestored)
		}
	}
	if n == 0 {
		t.Fatal("no cases")
	}
}
