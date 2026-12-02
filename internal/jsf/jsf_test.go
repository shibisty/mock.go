package jsf

import (
	"math"
	"testing"
	"time"

	"faker"

	"mock/internal/jsonv"
)

func TestFromGo(t *testing.T) {
	type named string
	when := time.Date(2020, 1, 2, 3, 4, 5, 6e6, time.UTC)
	cases := []struct {
		in   any
		want string
	}{
		{nil, "null"}, {"s", `"s"`}, {true, "true"}, {1.5, "1.5"}, {float32(2), "2"}, {3, "3"}, {int64(4), "4"},
		{int32(5), "5"}, {uint64(6), "6"}, {when, `"2020-01-02T03:04:05.006Z"`}, {[]string{"a", "b"}, `["a","b"]`},
		{map[string]int{"b": 2, "a": 1}, `{"a":1,"b":2}`}, {int8(7), "7"}, {uint8(8), "8"}, {named("n"), `"n"`},
		{[2]bool{true, false}, "[true,false]"},
	}
	for _, c := range cases {
		got, _ := jsonv.Stringify(fromGo(c.in))
		if got != c.want {
			t.Errorf("fromGo(%#v) = %s, want %s", c.in, got, c.want)
		}
	}
}

func TestGenerateAPI(t *testing.T) {
	g := New(SeedRandom("a"))
	g.SetRandom(SeedRandom("b"))
	g.SetFaker(faker.New(1))
	g.Option("ignored", jsonv.Undefined{})
	if _, err := g.Generate("not an object", nil); err == nil || err.Error() != "Invalid input, expecting object but given string" {
		t.Errorf("err %v", err)
	}
	if _, ok := g.opts["ignored"]; ok {
		t.Error("an undefined option was stored")
	}
	schema, _ := jsonv.Parse(`{"type":"object","required":["a"],"properties":{"a":{"x-faker":"person.firstName","type":"string"},"n":{"faker":"a.b.c"}}}`)
	if _, err := g.Generate(schema, nil); err == nil || err.Error() != "TypeError: Cannot read properties of undefined (reading 'b') in /" {
		t.Errorf("err %v", err)
	}
	d := dateOption(-1000.0)
	if math.IsNaN(float64(d)) {
		t.Error("relative date")
	}
	if !math.IsNaN(float64(dateOption(true))) {
		t.Error("a boolean date option should be invalid")
	}
	if g.by("decades") == g.by("decades") {
		t.Error("an unknown step should be NaN")
	}
}
