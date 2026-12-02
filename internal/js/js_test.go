package js

import (
	"encoding/json"
	"os"
	"testing"
	"unicode/utf16"
)

type nodeCase struct {
	Input              []uint16        `json:"input"`
	DecodeURIComponent json.RawMessage `json:"decodeURIComponent"`
	DecodeURI          json.RawMessage `json:"decodeURI"`
	EncodeURI          json.RawMessage `json:"encodeURI"`
	EncodeURIComponent json.RawMessage `json:"encodeURIComponent"`
	ToLowerCase        json.RawMessage `json:"toLowerCase"`
}

// expected decodes a result: a list of code units, or the name of the thrown error.
func expected(t *testing.T, raw json.RawMessage) (String, string) {
	t.Helper()
	var name string
	if json.Unmarshal(raw, &name) == nil {
		return nil, name
	}
	var units []uint16
	if err := json.Unmarshal(raw, &units); err != nil {
		t.Fatal(err)
	}
	return String(units), ""
}

func hasLoneSurrogate(s String) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0xD800 && c <= 0xDBFF && i+1 < len(s) && s[i+1] >= 0xDC00 && s[i+1] <= 0xDFFF {
			i++
			continue
		}
		if utf16.IsSurrogate(rune(c)) {
			return true
		}
	}
	return false
}

// TestNode compares with results recorded from Node.js (scripts/fixtures/js/export.mjs).
func TestNode(t *testing.T) {
	b, err := os.ReadFile("testdata/node.json")
	if err != nil {
		t.Fatal(err)
	}
	var data struct {
		Cases []nodeCase `json:"cases"`
	}
	if err := json.Unmarshal(b, &data); err != nil {
		t.Fatal(err)
	}
	if len(data.Cases) < 1000 {
		t.Fatalf("only %d cases", len(data.Cases))
	}
	check := func(name string, in String, got String, gotErr error, raw json.RawMessage) {
		t.Helper()
		want, wantErr := expected(t, raw)
		if wantErr != "" {
			if gotErr == nil {
				t.Errorf("%s(%q): got %q, want %s", name, in.String(), got.String(), wantErr)
			}
			return
		}
		if gotErr != nil || !got.Equal(want) {
			t.Errorf("%s(%q): got %v %v, want %v", name, in.String(), []uint16(got), gotErr, []uint16(want))
		}
	}
	for _, c := range data.Cases {
		in := String(c.Input)
		got, err := DecodeURIComponent(in)
		check("decodeURIComponent", in, got, err, c.DecodeURIComponent)
		got, err = DecodeURI(in)
		check("decodeURI", in, got, err, c.DecodeURI)
		got, err = EncodeURI(in)
		check("encodeURI", in, got, err, c.EncodeURI)
		got, err = EncodeURIComponent(in)
		check("encodeURIComponent", in, got, err, c.EncodeURIComponent)
		if !hasLoneSurrogate(in) {
			want, _ := expected(t, c.ToLowerCase)
			if got := ToLower(in.String()); got != want.String() {
				t.Errorf("toLowerCase(%q) = %q, want %q", in.String(), got, want.String())
			}
		}
	}
}

func TestStringHelpers(t *testing.T) {
	s := S("héllo 😀")
	if s.String() != "héllo 😀" || len(s) != 8 {
		t.Fatalf("round trip: %q %d", s.String(), len(s))
	}
	if String([]uint16{0xD800, 'a', 0xDC00}).String() != "�a�" {
		t.Error("lone surrogates")
	}
	if got := S("abcabc").IndexOf(S("c"), 3); got != 5 {
		t.Errorf("IndexOf = %d", got)
	}
	if S("abc").IndexOf(S(""), 7) != 3 || S("abc").IndexOf(S("x"), -1) != -1 || S("abc").IndexOf(S("a"), -5) != 0 {
		t.Error("IndexOf edge cases")
	}
	if S("a/b/").IndexOfUnit('/', 2) != 3 || S("a").IndexOfUnit('/', 0) != -1 {
		t.Error("IndexOfUnit")
	}
	if S("a@b@c").LastIndexOfUnit('@', 10) != 3 || S("a@b@c").LastIndexOfUnit('@', 2) != 1 || S("abc").LastIndexOfUnit('@', 1) != -1 {
		t.Error("LastIndexOfUnit")
	}
	if !S("abc").StartsWith(S("bc"), 1) || S("abc").StartsWith(S("bc"), -1) || S("abc").StartsWith(S("cd"), 2) {
		t.Error("StartsWith")
	}
	if S("ab").Equal(S("abc")) || !S("ab").Equal(S("ab")) || S("ab").Equal(S("ac")) {
		t.Error("Equal")
	}
	if Concat(S("a"), S("bc")).String() != "abc" || S("abcd").Slice(1, 3).String() != "bc" {
		t.Error("Concat/Slice")
	}
}
