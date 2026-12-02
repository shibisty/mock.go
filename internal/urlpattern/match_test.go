package urlpattern

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"mock/internal/fixture"
)

// toParams converts a recorded params object.
func toParams(t *testing.T, v any) Params {
	t.Helper()
	o, ok := v.(*fixture.Object)
	if !ok {
		t.Fatalf("params: %#v", v)
	}
	p := Params{}
	for _, k := range o.Keys {
		switch x := o.Values[k].(type) {
		case string:
			p[k] = x
		case []any:
			list := make([]string, len(x))
			for i, s := range x {
				list[i] = s.(string)
			}
			p[k] = list
		default:
			t.Fatalf("param %s: %#v", k, x)
		}
	}
	return p
}

// TestRecordedCalls replays every matchPattern() call recorded from @msw/url's and MSW's
// test suites.
func TestRecordedCalls(t *testing.T) {
	n := 0
	for _, file := range []string{"url-calls.jsonl", "calls.jsonl"} {
		calls, err := fixture.LoadCalls(filepath.Join("..", "..", "testdata", "msw", file))
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range calls {
			if c.Fn != "matchPattern" {
				continue
			}
			n++
			pattern := c.Args[0].(string)
			var input string
			switch x := c.Args[1].(type) {
			case string:
				input = x
			case fixture.URL:
				input = string(x)
			default:
				t.Fatalf("%s:%d: input %#v", file, c.Line, x)
			}
			got, err := Match(pattern, input)
			if c.Throws != nil {
				want := c.Throws.(fixture.Error).Message
				if err == nil || err.Error() != want {
					t.Errorf("%s:%d: Match(%q, %q) error %v, want %q", file, c.Line, pattern, input, err, want)
				}
				continue
			}
			if err != nil {
				t.Errorf("%s:%d: Match(%q, %q): %v", file, c.Line, pattern, input, err)
				continue
			}
			res := c.Result.(*fixture.Object)
			want := Result{Matches: res.Values["matches"].(bool), Params: toParams(t, res.Values["params"])}
			if got.Matches != want.Matches || !reflect.DeepEqual(got.Params, want.Params) {
				t.Errorf("%s:%d: Match(%q, %q) = %v, want %v (%s)", file, c.Line, pattern, input, got, want, c.Test)
			}
		}
	}
	if n < 1000 {
		t.Fatalf("only %d recorded calls", n)
	}
	t.Logf("%d recorded matchPattern calls", n)
}

func TestCacheEviction(t *testing.T) {
	for i := 0; i < patternCacheLimit+5; i++ {
		if _, err := Match("/p/"+strings.Repeat("x", i%7)+"/:id"+string(rune('a'+i%26))+strings.Repeat("y", i), "/p/1"); err != nil {
			t.Fatal(err)
		}
	}
	if len(cache.m) > patternCacheLimit || len(cache.order) != len(cache.m) {
		t.Errorf("cache size %d/%d", len(cache.m), len(cache.order))
	}
	if r := (Result{Matches: true, Params: Params{"a": "b"}}).String(); r != "{matches: true, params: map[a:b]}" {
		t.Errorf("String() = %q", r)
	}
}
