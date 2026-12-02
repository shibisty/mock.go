package jsonv

import (
	"encoding/json"
	"math"
	"os"
	"testing"
)

type nodeVectors struct {
	NumberToString [][2]any `json:"numberToString"`
	StringToNumber [][2]string
	Stringify      [][3]any
	ParseErrors    [][2]any `json:"parseErrors"`
}

func loadVectors(t *testing.T) nodeVectors {
	t.Helper()
	b, err := os.ReadFile("testdata/node.json")
	if err != nil {
		t.Fatal(err)
	}
	var v nodeVectors
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestNumberString(t *testing.T) {
	for _, c := range loadVectors(t).NumberToString {
		var f float64
		switch x := c[0].(type) {
		case float64:
			f = x
		case string:
			switch x {
			case "-0":
				f = math.Copysign(0, -1)
			case "NaN":
				f = math.NaN()
			case "Infinity":
				f = math.Inf(1)
			case "-Infinity":
				f = math.Inf(-1)
			}
		}
		if got := NumberString(f); got != c[1] {
			t.Errorf("NumberString(%v) = %q, want %q", c[0], got, c[1])
		}
		if got := ToString(f); got != c[1] {
			t.Errorf("ToString(%v) = %q, want %q", c[0], got, c[1])
		}
	}
}

func TestStringToNumber(t *testing.T) {
	for _, c := range loadVectors(t).StringToNumber {
		if got := NumberString(StringToNumber(c[0])); got != c[1] {
			t.Errorf("Number(%q) = %s, want %s", c[0], got, c[1])
		}
	}
}

func TestStringifyAndParse(t *testing.T) {
	for _, c := range loadVectors(t).Stringify {
		plain := c[1].(string)
		v, err := Parse(plain)
		if err != nil {
			t.Fatalf("Parse(%s): %v", plain, err)
		}
		if got, _ := Stringify(v); got != plain {
			t.Errorf("Stringify = %s, want %s", got, plain)
		}
		if got, _ := StringifyIndent(v, "  "); got != c[2].(string) {
			t.Errorf("StringifyIndent = %s, want %s", got, c[2])
		}
		if !Equal(v, DeepCopy(v)) {
			t.Errorf("DeepCopy(%s) differs", plain)
		}
	}
}

func TestParseErrors(t *testing.T) {
	for _, c := range loadVectors(t).ParseErrors {
		_, err := Parse(c[0].(string))
		if (err != nil) != (c[1] != nil) {
			t.Errorf("Parse(%q): error %v, want %v", c[0], err, c[1])
		}
		if err != nil && err.Error() == "" {
			t.Errorf("Parse(%q): empty error", c[0])
		}
	}
	bs := "\\"
	if v, err := Parse(`"` + bs + "ud83d" + bs + "ude00 " + bs + "ud83d" + bs + "u0041" + `"`); err != nil || v != "\U0001F600 \uFFFDA" {
		t.Errorf("surrogates: %q %v", v, err)
	}
}

func TestObject(t *testing.T) {
	o := NewObject()
	o.Set("b", 1.0)
	o.Set("2", 2.0)
	o.Set("a", 3.0)
	o.Set("1", 4.0)
	o.Set("01", 5.0)
	o.Set("4294967295", 6.0)
	want := []string{"1", "2", "b", "a", "01", "4294967295"}
	if got := o.Keys(); len(got) != len(want) {
		t.Fatalf("keys %v", got)
	}
	for i, k := range want {
		if o.Keys()[i] != k {
			t.Fatalf("keys %v, want %v", o.Keys(), want)
		}
	}
	o.Set("b", 7.0)
	if v, _ := o.Get("b"); v != 7.0 || !o.Has("b") || o.Has("zz") {
		t.Fatal("Set/Get/Has")
	}
	o.Delete("b")
	o.Delete("missing")
	if o.Has("b") || o.Len() != 5 {
		t.Fatal("Delete")
	}
	c := o.Clone().Assign(FromPairs(Pair{"x", nil}))
	if c.Len() != 6 || o.Len() != 5 || len(c.Entries()) != 6 {
		t.Fatal("Clone/Assign")
	}
	var nilObj *Object
	if nilObj.Len() != 0 || nilObj.Keys() != nil || nilObj.Has("a") || !IsUndefined(nilObj.Value("a")) {
		t.Fatal("nil object")
	}
	nilObj.Delete("a")
	if nilObj.Clone().Len() != 0 {
		t.Fatal("nil clone")
	}
}

func TestHelpers(t *testing.T) {
	cases := []struct {
		v      any
		typ    string
		truthy bool
		str    string
	}{
		{nil, "null", false, "null"},
		{Undefined{}, "undefined", false, "undefined"},
		{true, "boolean", true, "true"},
		{0.0, "number", false, "0"},
		{math.NaN(), "number", false, "NaN"},
		{"", "string", false, ""},
		{"x", "string", true, "x"},
		{[]any{1.0, nil, "a"}, "array", true, "1,,a"},
		{NewObject(), "object", true, "[object Object]"},
		{struct{}{}, "unknown", true, ""},
	}
	for _, c := range cases {
		if TypeOf(c.v) != c.typ || Truthy(c.v) != c.truthy || ToString(c.v) != c.str {
			t.Errorf("%v: %s %v %q", c.v, TypeOf(c.v), Truthy(c.v), ToString(c.v))
		}
	}
	if !IsObject(NewObject()) || IsObject([]any{}) || !Nullish(nil) || !Nullish(Undefined{}) || Nullish(0.0) {
		t.Error("IsObject/Nullish")
	}
	for v, want := range map[any]float64{nil: 0, true: 1, false: 0, 2.5: 2.5} {
		if ToNumber(v) != want {
			t.Errorf("ToNumber(%v)", v)
		}
	}
	if ToNumber([]any{"7"}) != 7 || !math.IsNaN(ToNumber(NewObject())) {
		t.Error("ToNumber of objects")
	}
	if _, ok := Stringify(Undefined{}); ok {
		t.Error("Stringify(undefined)")
	}
	if s, _ := Stringify([]any{Undefined{}, math.Inf(1)}); s != "[null,null]" {
		t.Error(s)
	}
	if s, _ := Stringify(FromPairs(Pair{"u", Undefined{}}, Pair{"a", 1.0})); s != `{"a":1}` {
		t.Error(s)
	}
	if QuoteString("a\x00\xff") != `"a\u0000�"` {
		t.Error(QuoteString("a\x00\xff"))
	}
	if Equal(1.0, "1") || Equal([]any{1.0}, []any{2.0}) || Equal(FromPairs(Pair{"a", 1.0}), FromPairs(Pair{"b", 1.0})) || !Equal(math.NaN(), math.NaN()) {
		t.Error("Equal")
	}
}
