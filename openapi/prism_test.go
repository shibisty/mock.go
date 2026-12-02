package openapi

import (
	"fmt"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"testing"

	"mock/internal/fixture"
	"mock/internal/jsonv"
)

// prismPending lists harness cases this port does not answer like Prism yet, with the reason.
var prismPending = map[string]string{}

// prismIntended lists harness cases where Prism 5.16 does not do what the case expects and
// this port does: these are checked against the case's own expectation instead of the
// recording. Prism's CLI pins json-schema-faker 0.5.9 and prism-http 0.5.8, so the options
// the CLI sets (x-json-schema-faker, --json-schema-faker-fillProperties) land in a copy
// the mocker never uses.
var prismIntended = map[string]bool{
	"dynamic-responses/dynamic_response_json_schema_faker_config.txt":                                        true,
	"json-schema-faker-fillProperties/fillProperties_false_json_schema_faker_config.txt":                     true,
	"json-schema-faker-fillProperties/fillProperties_false_json_schema_faker_config_fillProperties_true.txt": true,
}

// replayIntended answers a prismIntended case and compares the JSON body with the case's
// expectation: the same keys (expect-keysOnly) or the same value (otherwise).
func replayIntended(root string, c fixture.PrismCase) error {
	h, err := fixture.LoadHarness(root, c.File)
	if err != nil {
		return err
	}
	m, err := New([]byte(h.Spec), prismOptions(c.Server))
	if err != nil {
		return fmt.Errorf("load: %v", err)
	}
	ex := c.Exchanges[0]
	r := httptest.NewRequest(ex.Request.Method, ex.Request.Target, nil)
	res := m.respond(r)
	_, expBody, _ := strings.Cut(strings.ReplaceAll(h.Expect, "\r\n", "\n"), "\n\n")
	got, err1 := jsonv.Parse(string(res.body))
	want, err2 := jsonv.Parse(strings.TrimSpace(expBody))
	if err1 != nil || err2 != nil {
		return fmt.Errorf("body %s, want %s", res.body, expBody)
	}
	if h.Mode == "expect-keysOnly" {
		gk := append([]string(nil), got.(*jsonv.Object).Keys()...)
		wk := append([]string(nil), want.(*jsonv.Object).Keys()...)
		sort.Strings(gk)
		sort.Strings(wk)
		if strings.Join(gk, ",") != strings.Join(wk, ",") {
			return fmt.Errorf("keys %v, want %v", gk, wk)
		}
		return nil
	}
	if !jsonv.Equal(sortedJSON(got), sortedJSON(want)) {
		return fmt.Errorf("body %s, want %s", res.body, expBody)
	}
	return nil
}

func sortedJSON(v any) any {
	switch x := v.(type) {
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = sortedJSON(e)
		}
		return out
	case *jsonv.Object:
		ks := append([]string(nil), x.Keys()...)
		sort.Strings(ks)
		out := jsonv.NewObject()
		for _, k := range ks {
			out.Set(k, sortedJSON(x.Value(k)))
		}
		return out
	}
	return v
}

func prismOptions(args []string) Options {
	var o Options
	for _, a := range args {
		switch a {
		case "-d", "--dynamic":
			o.Dynamic = true
		case "--errors":
			o.Errors = true
		case "--cors=false":
			o.NoCORS = true
		case "--json-schema-faker-fillProperties=false":
			o.NoFillProperties = true
		}
	}
	return o
}

type caseResult struct {
	file string
	err  string
}

// replayPrismCase answers each recorded request and compares the answer with Prism's.
func replayPrismCase(root string, c fixture.PrismCase) error {
	h, err := fixture.LoadHarness(root, c.File)
	if err != nil {
		return err
	}
	m, err := New([]byte(h.Spec), prismOptions(c.Server))
	if err != nil {
		return fmt.Errorf("load: %v", err)
	}
	for i, ex := range c.Exchanges {
		var body string
		switch b := ex.Request.Body.(type) {
		case string:
			body = b
		case []byte:
			body = string(b)
		}
		r := httptest.NewRequest(ex.Request.Method, ex.Request.Target, strings.NewReader(body))
		r.RequestURI = ex.Request.Target
		for _, hv := range ex.Request.Headers {
			if strings.EqualFold(hv[0], "host") {
				r.Host = hv[1]
				continue
			}
			r.Header.Add(hv[0], hv[1])
		}
		if body == "" && r.Header.Get("Content-Length") == "" {
			r.ContentLength = 0
		}
		res := m.respond(r)
		want := ex.Response
		if res.status != want.Status {
			return fmt.Errorf("exchange %d: status %d, want %d (body %s; want %v)", i, res.status, want.Status, res.body, want.Body)
		}
		var got, exp []string
		for _, kv := range res.headers {
			if c.Dynamic && strings.EqualFold(kv[0], "content-length") {
				continue
			}
			got = append(got, strings.ToLower(kv[0])+": "+kv[1])
		}
		for _, kv := range want.Headers {
			if c.Dynamic && strings.EqualFold(kv[0], "content-length") {
				continue
			}
			exp = append(exp, strings.ToLower(kv[0])+": "+kv[1])
		}
		if strings.Join(got, "\n") != strings.Join(exp, "\n") {
			return fmt.Errorf("exchange %d: headers\n%s\nwant\n%s", i, strings.Join(got, "\n"), strings.Join(exp, "\n"))
		}
		if c.Dynamic {
			continue
		}
		var wantBody string
		switch b := want.Body.(type) {
		case string:
			wantBody = b
		case []byte:
			wantBody = string(b)
		}
		gotBody := string(res.body)
		if strings.EqualFold(ex.Request.Method, "HEAD") {
			gotBody = "" // Node sends no body for HEAD
		}
		if gotBody != wantBody {
			return fmt.Errorf("exchange %d: body\n%s\nwant\n%s", i, res.body, wantBody)
		}
	}
	return nil
}

func TestPrismHarness(t *testing.T) {
	replayPrism(t, "../testdata/prism/recorded.jsonl", "../testdata/prism/harness", "Prism harness cases")
}

// TestPrismExtra replays mock.go's own cases (scripts/fixtures/prism/specs) recorded
// against Prism: routing with servers, parameter styles, forms, security schemes, output
// violations, Postman collection features and more.
func TestPrismExtra(t *testing.T) {
	replayPrism(t, "../testdata/prism/extra.jsonl", "../scripts/fixtures/prism/specs", "extra cases")
}

func replayPrism(t *testing.T, recorded, root, what string) {
	cases, err := fixture.LoadPrism(recorded)
	if err != nil {
		t.Fatal(err)
	}
	passed := 0
	var failures []caseResult
	for _, c := range cases {
		replay := replayPrismCase
		if prismIntended[c.File] {
			replay = replayIntended
		}
		if err := replay(root, c); err != nil {
			failures = append(failures, caseResult{c.File, err.Error()})
			continue
		}
		passed++
	}
	sort.Slice(failures, func(i, j int) bool { return failures[i].file < failures[j].file })
	verbose := os.Getenv("PRISM_VERBOSE") != ""
	for _, f := range failures {
		if reason, ok := prismPending[f.file]; ok && !verbose {
			_ = reason
			continue
		}
		if verbose {
			t.Logf("%s: %s", f.file, f.err)
		} else {
			t.Errorf("%s: %s", f.file, f.err)
		}
	}
	intended := 0
	for _, c := range cases {
		if prismIntended[c.File] {
			intended++
		}
	}
	t.Logf("%s answered like Prism: %d of %d (%d of them checked against the case's expectation, see prismIntended)", what, passed, len(cases), intended)
}
