package ajv

import (
	"errors"
	"testing"

	"mock/internal/jsonv"
)

func schema(t *testing.T, s string) any {
	t.Helper()
	v, err := jsonv.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestDraftOf(t *testing.T) {
	cases := map[string]Draft{
		"https://json-schema.org/draft/2019-09/schema": Draft2019,
		"http://json-schema.org/draft/2020-12/schema#": Draft2020,
		"http://json-schema.org/draft-07/schema#":      Draft7,
		"undefined": Draft7,
	}
	for s, want := range cases {
		if got := DraftOf(s); got != want {
			t.Errorf("DraftOf(%q) = %v, want %v", s, got, want)
		}
	}
}

func TestValidate(t *testing.T) {
	// A $ref loop that never consumes data: Ajv overflows its stack, Prism reports nothing.
	loop := schema(t, `{"definitions": {"a": {"allOf": [{"$ref": "#/definitions/a"}]}}, "$ref": "#/definitions/a"}`)
	if _, _, err := Validate(loop, 1.0, Options{}); !errors.Is(err, ErrCompile) {
		t.Errorf("loop: %v", err)
	}
	// References resolve against Root when it is given.
	root := schema(t, `{"defs": {"s": {"type": "string"}}}`)
	errs, _, err := Validate(schema(t, `{"$ref": "#/defs/s"}`), 1.0, Options{Root: root})
	if err != nil || len(errs) != 1 || errs[0].Message != "must be string" {
		t.Errorf("root ref: %v %v", errs, err)
	}
	// Booleans are schemas too.
	if errs, _, _ := Validate(false, 1.0, Options{}); len(errs) != 1 || errs[0].Keyword != "false schema" {
		t.Errorf("false schema: %v", errs)
	}
	if errs, _, _ := Validate(true, 1.0, Options{}); len(errs) != 0 {
		t.Errorf("true schema: %v", errs)
	}
	// JavaScript-only regular expressions are skipped, not reported.
	errs, _, err = Validate(schema(t, `{"pattern": "^(?!x)", "patternProperties": {"(?=a)": {"type": "string"}}}`), "x", Options{})
	if err != nil || len(errs) != 0 {
		t.Errorf("lookahead: %v %v", errs, err)
	}
	if got := translateJSRegexp(`\` + "u0041" + `\u{1F600}\/`); got != `\x{0041}\x{1F600}/` {
		t.Errorf("translate: %s", got)
	}
}
