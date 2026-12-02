// Package github is the GitHub API preset. It is a port of @octokit/fixtures 23.1.1
// (recorded scenarios of the real GitHub REST API: requests and responses, normalized)
// and @octokit/fixtures-server 8.1.7 (the server that plays them for any client), both
// by the Octokit project, used to test Octokit's own clients:
//
//   - Scenarios and Fixtures give the 22 recorded scenarios ("get-repository",
//     "paginate-issues", "release-assets" ...);
//   - Mock plays fixtures the way @octokit/fixtures' mock does with nock: each recorded
//     request is answered once, with the recorded response, when method, path, query,
//     the recorded request headers and body match; Handlers puts it in front of an
//     http.Client (mock.Server);
//   - NewServer is the fixtures server (POST /fixtures {"scenario": ...}, then the
//     requests under the returned URL), and `mock github` its command line.
package github

import (
	"embed"
	"fmt"
	"path"
	"sort"
	"strings"

	"mock/internal/jsonv"
)

//go:embed scenarios/*.json
var scenarioFS embed.FS

// Fixture is a recorded request and its response (nock's definition format).
type Fixture struct {
	// Scope is the origin: "https://api.github.com:443".
	Scope string
	// Method is lowercase ("get").
	Method string
	// Path is the path with the query.
	Path string
	// Body is the request body: a string ("" for none) or a JSON value.
	Body any
	// ReqHeaders are the request headers that must match.
	ReqHeaders *jsonv.Object
	Status     int
	// Response is the body: a JSON value, a string, or hex when ResponseIsBinary.
	Response         any
	ResponseIsBinary bool
	// Headers are the response headers, in the recorded order.
	Headers *jsonv.Object
}

// Scenarios lists the recorded scenarios.
func Scenarios() []string {
	entries, _ := scenarioFS.ReadDir("scenarios")
	var names []string
	for _, e := range entries {
		names = append(names, strings.TrimSuffix(e.Name(), ".json"))
	}
	sort.Strings(names)
	return names
}

// Fixtures returns the fixtures of a scenario, in order.
func Fixtures(scenario string) ([]*Fixture, error) {
	b, err := scenarioFS.ReadFile(path.Join("scenarios", scenario+".json"))
	if err != nil {
		return nil, fmt.Errorf("github: scenario %q not found", scenario)
	}
	return ParseFixtures(b)
}

// ParseFixtures reads fixtures recorded with nock (a normalized-fixture.json).
func ParseFixtures(data []byte) ([]*Fixture, error) {
	v, err := jsonv.Parse(string(data))
	if err != nil {
		return nil, err
	}
	list, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("github: fixtures must be a JSON array")
	}
	out := make([]*Fixture, 0, len(list))
	for i, e := range list {
		o, ok := e.(*jsonv.Object)
		if !ok {
			return nil, fmt.Errorf("github: fixture %d is not an object", i)
		}
		f := &Fixture{Body: o.Value("body"), Response: o.Value("response"), Status: 200}
		f.Scope, _ = o.Value("scope").(string)
		f.Method, _ = o.Value("method").(string)
		f.Path, _ = o.Value("path").(string)
		if s, ok := o.Value("status").(float64); ok {
			f.Status = int(s)
		}
		f.ResponseIsBinary, _ = o.Value("responseIsBinary").(bool)
		if f.ReqHeaders, ok = o.Value("reqheaders").(*jsonv.Object); !ok {
			f.ReqHeaders = jsonv.NewObject()
		}
		if f.Headers, ok = o.Value("headers").(*jsonv.Object); !ok {
			f.Headers = jsonv.NewObject()
		}
		if jsonv.IsUndefined(f.Body) {
			f.Body = nil
		}
		out = append(out, f)
	}
	return out, nil
}

// clone copies a fixture deeply.
func (f *Fixture) clone() *Fixture {
	c := *f
	c.Body = jsonv.DeepCopy(f.Body)
	c.Response = jsonv.DeepCopy(f.Response)
	c.ReqHeaders = jsonv.DeepCopy(f.ReqHeaders).(*jsonv.Object)
	c.Headers = jsonv.DeepCopy(f.Headers).(*jsonv.Object)
	return &c
}

// mapStrings replaces every string of v (deeply) with fn's result, as
// @octokit/fixtures-server's mapValuesDeep does.
func mapStrings(v any, fn func(string) string) any {
	switch x := v.(type) {
	case string:
		return fn(x)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = mapStrings(e, fn)
		}
		return out
	case *jsonv.Object:
		o := jsonv.NewObject()
		for _, k := range x.Keys() {
			o.Set(k, mapStrings(x.Value(k), fn))
		}
		return o
	}
	return v
}

func (f *Fixture) mapStrings(fn func(string) string) {
	f.Scope = fn(f.Scope)
	f.Method = fn(f.Method)
	f.Path = fn(f.Path)
	f.Body = mapStrings(f.Body, fn)
	f.ReqHeaders = mapStrings(f.ReqHeaders, fn).(*jsonv.Object)
	f.Response = mapStrings(f.Response, fn)
	f.Headers = mapStrings(f.Headers, fn).(*jsonv.Object)
}
