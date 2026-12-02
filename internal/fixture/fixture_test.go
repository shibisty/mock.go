package fixture

import (
	"math"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDecodeSpecialValues(t *testing.T) {
	cases := []struct {
		json string
		want any
	}{
		{`null`, nil},
		{`true`, true},
		{`"s"`, "s"},
		{`1.5`, 1.5},
		{`{"$undefined":true}`, Undefined{}},
		{`{"$url":"https://a.test/"}`, URL("https://a.test/")},
		{`{"$regexp":["a+","gi"]}`, RegExp{Source: "a+", Flags: "gi"}},
		{`{"$headers":[["a","1"],["b","2"]]}`, Headers{{"a", "1"}, {"b", "2"}}},
		{`{"$map":[["k",1]]}`, Map{{Key: "k", Value: 1.0}}},
		{`{"$set":[1,"x"]}`, Set{1.0, "x"}},
		{`{"$function":"f"}`, Function{Name: "f"}},
		{`{"$error":{"name":"TypeError","message":"bad"}}`, Error{Name: "TypeError", Message: "bad"}},
		{`{"$bytes":"AAE="}`, []byte{0, 1}},
		{`{"$consumed":true}`, Opaque{Kind: "consumed", Value: true}},
		{`[1,{"$undefined":true}]`, []any{1.0, Undefined{}}},
		{`{"$file":{"type":"text/plain","body":"hi","name":"a.txt"}}`, File{Name: "a.txt", Named: true, Type: "text/plain", Body: "hi"}},
		{`{"$file":{"type":"","body":""}}`, File{Body: ""}},
		{`{"$formdata":[["a","1"],["f",{"$file":{"type":"","body":"x","name":"f"}}]]}`, FormData{{Name: "a", Value: "1"}, {Name: "f", Value: File{Name: "f", Named: true, Body: "x"}}}},
	}
	for _, c := range cases {
		got, err := Decode([]byte(c.json))
		if err != nil {
			t.Fatalf("%s: %v", c.json, err)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %#v, want %#v", c.json, got, c.want)
		}
	}
}

func TestDecodeNumbers(t *testing.T) {
	check := func(js string, ok func(float64) bool) {
		t.Helper()
		v, err := Decode([]byte(js))
		if err != nil {
			t.Fatal(err)
		}
		if f, isF := v.(float64); !isF || !ok(f) {
			t.Errorf("%s: got %v", js, v)
		}
	}
	check(`{"$number":"NaN"}`, math.IsNaN)
	check(`{"$number":"Infinity"}`, func(f float64) bool { return math.IsInf(f, 1) })
	check(`{"$number":"-Infinity"}`, func(f float64) bool { return math.IsInf(f, -1) })
	check(`{"$number":"-0"}`, func(f float64) bool { return f == 0 && math.Signbit(f) })

	v, err := Decode([]byte(`{"$bigint":"123456789012345678901234567890"}`))
	if err != nil {
		t.Fatal(err)
	}
	want, _ := new(big.Int).SetString("123456789012345678901234567890", 10)
	if v.(*big.Int).Cmp(want) != 0 {
		t.Errorf("bigint: got %v", v)
	}
}

func TestDecodeObjects(t *testing.T) {
	v, err := Decode([]byte(`{"b":1,"a":{"$url":"u"}}`))
	if err != nil {
		t.Fatal(err)
	}
	o := v.(*Object)
	if !reflect.DeepEqual(o.Keys, []string{"b", "a"}) {
		t.Errorf("key order: %v", o.Keys)
	}
	if got, _ := o.Get("a"); got != URL("u") {
		t.Errorf("nested special: %#v", got)
	}
	if !reflect.DeepEqual(o.SortedKeys(), []string{"a", "b"}) {
		t.Errorf("sorted keys: %v", o.SortedKeys())
	}

	// A plain object whose own key starts with "$" is wrapped in $object and stays plain,
	// while its values are still decoded.
	v, err = Decode([]byte(`{"$object":{"$url":{"$url":"x"},"k":1}}`))
	if err != nil {
		t.Fatal(err)
	}
	o = v.(*Object)
	if !reflect.DeepEqual(o.Keys, []string{"$url", "k"}) {
		t.Fatalf("$object keys: %v", o.Keys)
	}
	if got, _ := o.Get("$url"); got != URL("x") {
		t.Errorf("$object value: %#v", got)
	}

	req, err := Decode([]byte(`{"$request":{"method":"POST","url":"http://a/","headers":[["Content-Type","text/plain"]],"body":"hi"}}`))
	if err != nil {
		t.Fatal(err)
	}
	r := req.(*Request)
	if r.Method != "POST" || r.URL != "http://a/" || r.Body != "hi" || r.Headers.Get("content-type")[0] != "text/plain" {
		t.Errorf("request: %#v", r)
	}
	res, err := Decode([]byte(`{"$response":{"status":201,"statusText":"Created","type":"default","headers":[],"body":null}}`))
	if err != nil {
		t.Fatal(err)
	}
	if rr := res.(*Response); rr.Status != 201 || rr.StatusText != "Created" || rr.Body != nil {
		t.Errorf("response: %#v", rr)
	}
}

func TestDecodeErrors(t *testing.T) {
	for _, js := range []string{
		``, `[1,`, `{"a":1}x`, `{"$number":"x"}`, `{"$bigint":"x"}`, `{"$url":1}`,
		`{"$regexp":"x"}`, `{"$headers":[["a"]]}`, `{"$headers":[["a",1]]}`, `{"$headers":1}`,
		`{"$map":1}`, `{"$map":[[1]]}`, `{"$set":1}`, `{"$error":1}`, `{"$bytes":"!"}`,
		`{"$object":1}`, `{"$request":1}`, `{"$request":{"headers":1}}`, `{"$response":1}`,
		`{"$response":{"headers":1}}`, `{"$nope":1}`, `{"$file":1}`, `{"$formdata":1}`, `{"$formdata":[1]}`,
	} {
		if _, err := Decode([]byte(js)); err == nil {
			t.Errorf("%q: expected an error", js)
		}
	}
}

func writeFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadCalls(t *testing.T) {
	path := writeFile(t, "calls.jsonl", `{"module":"m","fn":"f","test":"t","location":"http://localhost/","args":[1],"result":2}

{"module":"m","fn":"g","test":"t","args":[],"async":true,"throws":{"$error":{"name":"E","message":"x"}}}
`)
	calls, err := LoadCalls(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[0].Result != 2.0 || calls[0].Location != "http://localhost/" || calls[1].Location != "" || calls[1].Throws != (Error{Name: "E", Message: "x"}) || !calls[1].Async || calls[1].Line != 3 {
		t.Errorf("calls: %#v", calls)
	}
	for _, bad := range []string{`{"fn":"f"}`, `{"args":[]}`, `[1]`, `{`} {
		if _, err := LoadCalls(writeFile(t, "bad.jsonl", bad)); err == nil {
			t.Errorf("%s: expected an error", bad)
		}
	}
	if _, err := LoadCalls(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("missing file: expected an error")
	}
}

func TestLoadExchanges(t *testing.T) {
	path := writeFile(t, "ex.jsonl", `{"kind":"response:mocked","test":"t","requestId":1,"request":{"$request":{"method":"GET","url":"http://a/","headers":[],"body":null}},"response":{"$response":{"status":200,"statusText":"OK","type":"default","headers":[],"body":"x"}}}
{"kind":"unhandledException","test":"t","requestId":2,"error":{"name":"Error","message":"boom"}}
`)
	ex, err := LoadExchanges(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(ex) != 2 || ex[0].Request.Method != "GET" || ex[0].Response.Body != "x" || ex[1].Error.Message != "boom" || ex[1].RequestID != 2 {
		t.Errorf("exchanges: %#v", ex)
	}
	if _, err := LoadExchanges(writeFile(t, "bad.jsonl", `{"test":"t"}`)); err == nil {
		t.Error("expected an error for an exchange without kind")
	}
}

func TestLoadPrism(t *testing.T) {
	path := writeFile(t, "p.jsonl", `{"file":"a/b.txt","test":"T","dynamic":true,"server":["mock","-p","4010","${document}"],"exchanges":[{"request":{"method":"GET","target":"/x","headers":[["Host","127.0.0.1:4010"]],"body":""},"response":{"status":200,"statusText":"OK","headers":[["content-type","text/plain"]],"body":"hi"}}]}
`)
	cases, err := LoadPrism(path)
	if err != nil {
		t.Fatal(err)
	}
	c := cases[0]
	if c.File != "a/b.txt" || !c.Dynamic || len(c.Server) != 4 || c.Exchanges[0].Request.Body != nil || c.Exchanges[0].Response.Body != "hi" || c.Exchanges[0].Response.Status != 200 {
		t.Errorf("case: %#v", c)
	}
	for _, bad := range []string{
		`{"exchanges":[1]}`,
		`{"exchanges":[{"request":{}}]}`,
		`{"exchanges":[{"request":{"headers":1},"response":{"headers":[]}}]}`,
		`{"exchanges":[{"request":{"headers":[]},"response":{"headers":1}}]}`,
	} {
		if _, err := LoadPrism(writeFile(t, "bad.jsonl", bad)); err == nil {
			t.Errorf("%s: expected an error", bad)
		}
	}
}

func TestParseHarness(t *testing.T) {
	h := ParseHarness("====test====\nHello\n====spec====\nopenapi: 3.0.2\n====server====\nmock -p 4010 ${document}\n====command====\ncurl -i http://localhost:4010/\n====expect-loose====\nHTTP/1.1 200 OK\n")
	if h.Test != "Hello\n" || h.Spec != "openapi: 3.0.2\n" || h.Server != "mock -p 4010 ${document}\n" ||
		h.Command != "curl -i http://localhost:4010/\n" || h.Expect != "HTTP/1.1 200 OK\n" || h.Mode != "expect-loose" {
		t.Errorf("parsed: %#v", h)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x.txt"), []byte("====test====\nT\n====expect-keysOnly====\nE\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h, err := LoadHarness(dir, "x.txt")
	if err != nil || h.Mode != "expect-keysOnly" || h.Expect != "E\n" {
		t.Errorf("LoadHarness: %#v %v", h, err)
	}
	if _, err := LoadHarness(dir, "missing.txt"); err == nil {
		t.Error("expected an error for a missing file")
	}
}

func TestMarshalIndent(t *testing.T) {
	if got := MarshalIndent(map[string]int{"a": 1}); got != "{\n  \"a\": 1\n}" {
		t.Errorf("got %q", got)
	}
	if got := MarshalIndent(make(chan int)); got == "" {
		t.Error("expected a fallback rendering")
	}
}
