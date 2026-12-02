package mock

// The reference recordings in testdata/ and the porting checklist.
//
// Every recorded MSW function and every Prism harness case must be listed here, either as
// ported (replayed by a test) or as pending. A re-export that brings a new function or case
// fails this test until it is listed, so nothing recorded is silently ignored.

import (
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"mock/internal/fixture"
)

// mswFunctions lists the recorded MSW and @msw/url functions and whether they are ported:
// replayed by internal/urlpattern (matchPattern), calls_test.go and
// response_replay_test.go.
var mswFunctions = map[string]string{
	"@msw/url.matchPattern":                                                  "ported",
	"core/utils/matching/match-request-url.matchRequestUrl":                  "ported",
	"core/utils/matching/normalize-path.normalizePath":                       "ported",
	"utils/get-clean-url-string.getCleanUrlString":                           "ported",
	"core/utils/url/get-absolute-url.getAbsoluteUrl":                         "ported",
	"core/utils/url/is-absolute-url.isAbsoluteUrl":                           "ported",
	"core/utils/request/to-public-url.toPublicUrl":                           "ported",
	"core/utils/request/get-all-accepted-mime-types.getAllAcceptedMimeTypes": "ported",
	"core/utils/request/get-request-cookies.getAllRequestCookies":            "ported",
	"core/utils/internal/parse-multipart-data.parseMultipartData":            "ported",
	"core/utils/internal/is-string-equal.isStringEqual":                      "ported",
	"core/utils/internal/json-parse.jsonParse":                               "ported",
	"graphql/parse-graphql-request.parseGraphQLRequest":                      "ported",
	"graphql/parse-graphql-request.parseDocumentNode":                        "ported",
	"utils/is-common-asset-request.isCommonAssetRequest":                     "ported",
	"http/http-response.HttpResponse.text":                                   "ported",
	"http/http-response.HttpResponse.json":                                   "ported",
	"http/http-response.HttpResponse.xml":                                    "ported",
	"http/http-response.HttpResponse.html":                                   "ported",
	"http/http-response.HttpResponse.arrayBuffer":                            "ported",
	"http/http-response.HttpResponse.formData":                               "ported",
}

// exchangeKinds are the setupServer life-cycle events in exchanges.jsonl.
var exchangeKinds = map[string]bool{
	"request:start": true, "request:match": true, "request:unhandled": true,
	"response:mocked": true, "response:bypass": true, "unhandledException": true,
}

func TestMSWFixtures(t *testing.T) {
	seen := map[string]int{}
	for _, file := range []string{"calls.jsonl", "url-calls.jsonl"} {
		calls, err := fixture.LoadCalls(filepath.Join("testdata", "msw", file))
		if err != nil {
			t.Fatal(err)
		}
		if len(calls) == 0 {
			t.Fatalf("%s is empty", file)
		}
		for _, c := range calls {
			seen[c.Module+"."+c.Fn]++
		}
	}
	for name, n := range seen {
		if _, ok := mswFunctions[name]; !ok {
			t.Errorf("recorded function %s (%d calls) is not in the porting checklist", name, n)
		}
	}
	ported := 0
	for name, status := range mswFunctions {
		if seen[name] == 0 {
			t.Errorf("checklist function %s has no recorded calls", name)
		}
		if status == "ported" {
			ported++
			if _, ok := callReplayers[name]; !ok && name != "@msw/url.matchPattern" {
				t.Errorf("%s is marked ported but has no replayer", name)
			}
		}
	}
	t.Logf("MSW functions ported: %d of %d", ported, len(mswFunctions))

	exchanges, err := fixture.LoadExchanges(filepath.Join("testdata", "msw", "exchanges.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	tests := map[string]bool{}
	for _, e := range exchanges {
		if !exchangeKinds[e.Kind] {
			t.Errorf("line %d: unknown exchange kind %q", e.Line, e.Kind)
		}
		// MSW emits some unhandled exceptions without the request.
		if e.Request == nil && e.Kind != "unhandledException" {
			t.Errorf("line %d: %s without a request", e.Line, e.Kind)
		}
		if (e.Kind == "response:mocked" || e.Kind == "response:bypass") && e.Response == nil {
			t.Errorf("line %d: %s without a response", e.Line, e.Kind)
		}
		tests[e.Test] = true
	}
	t.Logf("MSW: %d functions (%d calls), %d exchanges from %d tests", len(seen), total(seen), len(exchanges), len(tests))
}

// prismChecklist lists every harness directory with its porting status. openapi's
// TestPrismHarness replays the cases; TestPrismFixtures only checks that none is missing.
var prismChecklist = map[string]string{
	"content-negotiation": "ported", "cors": "ported", "default-responses": "ported",
	"deprecated-keyword": "ported", "empty-responses": "ported", "head-requests": "ported",
	"multi-process-mode": "ported", "range-status-codes": "ported", "references": "ported",
	"routing": "ported", "security": "ported", "selecting-examples": "ported",
	"serialization": "ported", "static-examples": "ported", "validate-body-params": "ported",
	"validate-header-params": "ported", "validate-path-params": "ported",
	"validate-query-params": "ported", "violations": "ported", ".": "ported",
	// Dynamic answers are random in Prism (it does not seed faker), so status and headers
	// are replayed: sl-violations tells whether the body follows its schema. The generator
	// itself is replayed against testdata/prism/jsf.jsonl.
	"dynamic-responses":                "ported",
	"generated-responses":              "ported",
	"json-schema-faker-fillProperties": "ported",
}

var statusLine = regexp.MustCompile(`^HTTP/1\.1 (\d{3})`)

func TestPrismFixtures(t *testing.T) {
	root := filepath.Join("testdata", "prism", "harness")
	cases, err := fixture.LoadPrism(filepath.Join("testdata", "prism", "recorded.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("recorded.jsonl is empty")
	}
	dirs := map[string]int{}
	dynamic := 0
	for _, c := range cases {
		if c.Dynamic {
			dynamic++
		}
		dir := filepath.ToSlash(filepath.Dir(c.File))
		dirs[dir]++
		if prismChecklist[dir] == "" {
			t.Errorf("%s: harness directory %q is not in the porting checklist", c.File, dir)
		}
		spec, err := fixture.LoadHarness(root, c.File)
		if err != nil {
			t.Errorf("%s: %v", c.File, err)
			continue
		}
		if spec.Spec == "" || spec.Command == "" || spec.Mode == "" {
			t.Errorf("%s: incomplete harness file", c.File)
		}
		if len(c.Exchanges) != 1 {
			t.Errorf("%s: %d exchanges, want 1", c.File, len(c.Exchanges))
			continue
		}
		// The recording must agree with the harness's own expectation.
		m := statusLine.FindStringSubmatch(strings.TrimSpace(spec.Expect))
		if m == nil {
			t.Errorf("%s: no status line in the expectation", c.File)
			continue
		}
		if want, _ := strconv.Atoi(m[1]); c.Exchanges[0].Response.Status != want {
			t.Errorf("%s: recorded status %d, harness expects %d", c.File, c.Exchanges[0].Response.Status, want)
		}
	}
	names := make([]string, 0, len(dirs))
	for d := range dirs {
		names = append(names, d)
	}
	sort.Strings(names)
	t.Logf("Prism: %d harness cases in %d directories, %d of them dynamic", len(cases), len(names), dynamic)
}

func total(m map[string]int) int {
	n := 0
	for _, v := range m {
		n += v
	}
	return n
}
