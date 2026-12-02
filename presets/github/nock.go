package github

// The part of nock 13.5 that @octokit/fixtures uses: nock.define, request matching, the
// pending list and the replies.

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"

	"mock"
	"mock/internal/jsonv"
)

// Mock plays fixtures: each one answers one request.
type Mock struct {
	mu           sync.Mutex
	interceptors []*interceptor
}

type interceptor struct {
	fixture *Fixture
	origin  string // "https://api.github.com:443"
	path    string // without the query when queries != nil
	queries url.Values
	key     string // "GET https://api.github.com:443/path?query"
	done    bool
}

// NewMock defines fixtures (fixtures.mock of @octokit/fixtures). additions, if not nil,
// changes each fixture first (a copy).
func NewMock(fixtures []*Fixture, additions func(*Fixture) *Fixture) *Mock {
	m := &Mock{}
	for _, f := range fixtures {
		f = f.clone()
		if additions != nil {
			f = additions(f)
		}
		it := &interceptor{fixture: f, origin: normalizeOrigin(f.Scope), path: f.Path}
		it.key = strings.ToUpper(f.Method) + " " + f.Scope + f.Path
		if i := strings.IndexByte(f.Path, '?'); i >= 0 {
			it.path = f.Path[:i]
			it.queries = parseQuery(f.Path[i+1:])
		}
		m.interceptors = append(m.interceptors, it)
	}
	return m
}

// normalizeOrigin is "proto://host:port" with the default port spelled out.
func normalizeOrigin(scope string) string {
	u, err := url.Parse(scope)
	if err != nil {
		return scope
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	return u.Scheme + "://" + u.Hostname() + ":" + port
}

// parseQuery is Node's querystring.parse ("+" is a space; repeated keys are arrays).
func parseQuery(s string) url.Values {
	v := url.Values{}
	if s == "" {
		return v
	}
	for _, part := range strings.Split(s, "&") {
		if part == "" {
			continue
		}
		k, val, _ := strings.Cut(part, "=")
		k, _ = url.QueryUnescape(k)
		val, _ = url.QueryUnescape(val)
		v[k] = append(v[k], val)
	}
	return v
}

// Pending lists the fixtures not played yet ("GET https://api.github.com:443/user").
func (m *Mock) Pending() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, it := range m.interceptors {
		if !it.done {
			out = append(out, it.key)
		}
	}
	return out
}

// IsDone reports whether every fixture was played.
func (m *Mock) IsDone() bool { return len(m.Pending()) == 0 }

// Done returns an error listing the fixtures not played yet.
func (m *Mock) Done() error {
	if p := m.Pending(); len(p) > 0 {
		return fmt.Errorf("Mocks not yet satisfied:\n%s", strings.Join(p, "\n"))
	}
	return nil
}

// request is what nock knows of a request.
type request struct {
	method  string
	origin  string
	path    string // with the query
	headers http.Header
	body    string
}

func (it *interceptor) match(r *request) bool {
	f := it.fixture
	if strings.ToUpper(f.Method) != r.method {
		return false
	}
	for _, k := range f.ReqHeaders.Keys() {
		want := jsonv.ToString(f.ReqHeaders.Value(k))
		var got string
		var ok bool
		if strings.EqualFold(k, "host") {
			// nock skips host unless both have it; requests always do.
			got, ok = hostOf(r.origin), true
		} else if vs := r.headers.Values(k); len(vs) > 0 {
			got, ok = strings.Join(vs, ", "), true
		}
		if !ok || got != want {
			return false
		}
	}
	p := r.path
	if it.queries != nil {
		pathname, search, _ := strings.Cut(p, "?")
		if !reflect.DeepEqual(map[string][]string(it.queries), map[string][]string(parseQuery(search))) {
			return false
		}
		p = pathname
	}
	if r.origin != it.origin || p != it.path {
		return false
	}
	return matchBody(r.headers.Get("Content-Type"), f.Body, r.body)
}

func hostOf(origin string) string {
	u, err := url.Parse(origin)
	if err != nil {
		return origin
	}
	if (u.Scheme == "https" && u.Port() == "443") || (u.Scheme == "http" && u.Port() == "80") {
		return u.Hostname()
	}
	return u.Host
}

var lineEndings = strings.NewReplacer("\r\n", "", "\n", "", "\r", "")

// matchBody is nock's matchBody for string and JSON specs.
func matchBody(contentType string, spec any, body string) bool {
	if spec == nil {
		return true
	}
	multipart := strings.Contains(contentType, "multipart")
	if s, ok := spec.(string); ok {
		if !multipart {
			s, body = lineEndings.Replace(s), lineEndings.Replace(body)
		}
		return s == body
	}
	var actual any
	if v, err := jsonv.Parse(body); err == nil {
		actual = v
	} else if strings.Contains(contentType, "application/x-www-form-urlencoded") {
		o := jsonv.NewObject()
		for k, vs := range parseQuery(body) {
			if len(vs) == 1 {
				o.Set(k, vs[0])
			} else {
				arr := make([]any, len(vs))
				for i, v := range vs {
					arr[i] = v
				}
				o.Set(k, arr)
			}
		}
		actual = o
		spec = stringValues(spec)
	} else {
		return false
	}
	return dataEqual(spec, actual)
}

// dataEqual compares JSON values regardless of key order.
func dataEqual(a, b any) bool {
	switch x := a.(type) {
	case *jsonv.Object:
		y, ok := b.(*jsonv.Object)
		if !ok || x.Len() != y.Len() {
			return false
		}
		for _, k := range x.Keys() {
			v, ok := y.Get(k)
			if !ok || !dataEqual(x.Value(k), v) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !dataEqual(x[i], y[i]) {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(a, b)
}

// take returns the first pending interceptor that matches r and marks it played.
func (m *Mock) take(r *request) *interceptor {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, it := range m.interceptors {
		if !it.done && it.match(r) {
			it.done = true
			return it
		}
	}
	return nil
}

// reply is the recorded response: status, headers in order, body.
func (it *interceptor) reply() (int, [][2]string, []byte) {
	f := it.fixture
	var body []byte
	switch x := f.Response.(type) {
	case string:
		if f.ResponseIsBinary {
			body, _ = hex.DecodeString(x)
		} else {
			body = []byte(x)
		}
	case nil:
	default:
		s, _ := jsonv.Stringify(x)
		body = []byte(s)
	}
	var headers [][2]string
	for _, k := range f.Headers.Keys() {
		switch v := f.Headers.Value(k).(type) {
		case []any:
			for _, e := range v {
				headers = append(headers, [2]string{k, jsonv.ToString(e)})
			}
		default:
			headers = append(headers, [2]string{k, jsonv.ToString(v)})
		}
	}
	return f.Status, headers, body
}

func readRequest(r *http.Request, origin string) (*request, error) {
	var body []byte
	if r.Body != nil {
		var err error
		if body, err = io.ReadAll(r.Body); err != nil {
			return nil, err
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
	}
	h := r.Header.Clone()
	if h.Get("Content-Length") == "" && r.ContentLength >= 0 {
		switch {
		case r.ContentLength > 0:
			h.Set("Content-Length", strconv.FormatInt(r.ContentLength, 10))
		case r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodTrace && r.Method != http.MethodConnect:
			// Node sends "Content-Length: 0" for these methods without a body, and
			// fixtures recorded it.
			h.Set("Content-Length", "0")
		}
	}
	return &request{method: r.Method, origin: origin, path: r.URL.RequestURI(), headers: h, body: string(body)}, nil
}

// Handlers answers the requests the fixtures were recorded for (on their own hosts,
// such as https://api.github.com) in front of an http.Client: a request no pending
// fixture matches falls through to the server's other handlers.
func (m *Mock) Handlers() []mock.Handler {
	seen := map[string]bool{}
	var out []mock.Handler
	for _, it := range m.interceptors {
		u, err := url.Parse(it.fixture.Scope)
		if err != nil {
			continue
		}
		origin := u.Scheme + "://" + u.Hostname()
		if p := u.Port(); p != "" && !((u.Scheme == "https" && p == "443") || (u.Scheme == "http" && p == "80")) {
			origin += ":" + p
		}
		if seen[origin] {
			continue
		}
		seen[origin] = true
		out = append(out, mock.All(origin+"/*", func(c *mock.Context) *mock.Response {
			req, err := readRequest(c.Request, normalizeOrigin(origin))
			if err != nil {
				return nil
			}
			it := m.take(req)
			if it == nil {
				return nil
			}
			status, headers, body := it.reply()
			h := http.Header{}
			for _, kv := range headers {
				h.Add(kv[0], kv[1])
			}
			return mock.NewResponse(body, mock.Init{Status: status, Header: h})
		}))
	}
	return out
}

// stringValues casts the scalars of a urlencoded body spec to strings, as nock does.
func stringValues(v any) any {
	switch x := v.(type) {
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = stringValues(e)
		}
		return out
	case *jsonv.Object:
		o := jsonv.NewObject()
		for _, k := range x.Keys() {
			o.Set(k, stringValues(x.Value(k)))
		}
		return o
	}
	return jsonv.ToString(v)
}
