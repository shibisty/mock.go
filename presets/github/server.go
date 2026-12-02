package github

// @octokit/fixtures-server 8.1.7: its CLI's express app (cors, GET /ping) and its
// middleware (POST /fixtures, the proxies to the loaded fixtures).

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"html"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mock/internal/jsonv"
)

// Options configure NewServer; the zero value is the CLI's default.
type Options struct {
	// Port is used for the default FixturesURL (default 3000).
	Port int
	// FixturesURL is the address in the URLs of loaded fixtures (default
	// http://localhost:<Port>).
	FixturesURL string
	// TTL is how long a loaded scenario lives (default 60s).
	TTL time.Duration
	// Fixtures are the scenarios by name (default: the bundled ones).
	Fixtures map[string][]*Fixture
	// Logf logs debug messages (default: nothing).
	Logf func(format string, args ...any)
	// newID makes fixture ids (tests).
	newID func() string
}

// Server is the fixtures server.
type Server struct {
	opts   Options
	hosts  map[string]bool
	mu     sync.Mutex
	loaded map[string]*loaded
}

type loaded struct {
	mock  *Mock
	timer *time.Timer
}

// NewServer returns the fixtures server.
func NewServer(opts Options) *Server {
	if opts.Port == 0 {
		opts.Port = 3000
	}
	if opts.FixturesURL == "" {
		opts.FixturesURL = fmt.Sprintf("http://localhost:%d", opts.Port)
	}
	if opts.TTL == 0 {
		opts.TTL = 60 * time.Second
	}
	if opts.Fixtures == nil {
		opts.Fixtures = map[string][]*Fixture{}
		for _, name := range Scenarios() {
			opts.Fixtures[name], _ = Fixtures(name)
		}
	}
	if opts.Logf == nil {
		opts.Logf = func(string, ...any) {}
	}
	if opts.newID == nil {
		opts.newID = randomID
	}
	s := &Server{opts: opts, hosts: map[string]bool{}, loaded: map[string]*loaded{}}
	for _, list := range opts.Fixtures {
		for _, f := range list {
			if u, err := url.Parse(f.Scope); err == nil {
				s.hosts[u.Hostname()] = true
			}
		}
	}
	return s
}

// randomID is Math.random().toString(36).substr(2): about 11 base-36 digits.
func randomID() string {
	n, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 52))
	s := strconv.FormatInt(n.Int64(), 36)
	return s
}

var urlInString = regexp.MustCompile(`https?://([^/]+)/`)

// additions are fixtures-server's: URLs point to the server, the response length is
// recomputed, and the fixture id becomes part of the host.
func (s *Server) additions(id string) func(*Fixture) *Fixture {
	return func(f *Fixture) *Fixture {
		f.mapStrings(func(v string) string {
			return urlInString.ReplaceAllString(v, s.opts.FixturesURL+"/$1/"+id+"/")
		})
		if !f.ResponseIsBinary {
			var n int
			switch x := f.Response.(type) {
			case string:
				n = len(x)
			default:
				t, _ := jsonv.Stringify(x)
				n = len(t)
			}
			f.Headers.Set("content-length", strconv.Itoa(n))
		}
		u, err := url.Parse(f.Scope)
		if err == nil {
			host := "fixtures-" + id + "." + u.Hostname()
			f.Scope = u.Scheme + "://" + host + ":" + u.Port()
			f.ReqHeaders.Set("host", host)
		}
		return f
	}
}

func (s *Server) get(id string) *Mock {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l := s.loaded[id]; l != nil {
		return l.mock
	}
	return nil
}

func (s *Server) remove(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l := s.loaded[id]; l != nil {
		l.timer.Stop()
		delete(s.loaded, id)
	}
}

// ServeHTTP answers like the express app of fixtures-server's CLI.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Powered-By", "Express")
	// cors(): every response, and the preflight answer.
	h.Set("Access-Control-Allow-Origin", "*")
	if r.Method == http.MethodOptions {
		h.Set("Access-Control-Allow-Methods", "GET,HEAD,PUT,PATCH,POST,DELETE")
		if v := r.Header.Get("Access-Control-Request-Headers"); v != "" {
			h.Set("Access-Control-Allow-Headers", v)
			h.Add("Vary", "Access-Control-Request-Headers")
		}
		h.Set("Content-Length", "0")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	switch {
	case r.URL.Path == "/ping" && (r.Method == http.MethodGet || r.Method == http.MethodHead):
		sendJSON(w, r, http.StatusOK, jsonv.FromPairs(jsonv.Pair{Key: "ok", Value: true}))
		return
	case r.URL.Path == "/fixtures" && r.Method == http.MethodPost:
		s.load(w, r)
		return
	}
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 3)
	if len(parts) >= 2 && s.hosts[parts[0]] && parts[1] != "" {
		rest := "/"
		if len(parts) == 3 {
			rest += parts[2]
		}
		s.proxy(w, r, parts[0], parts[1], rest)
		return
	}
	notFound(w, r)
}

// load is POST /fixtures.
func (s *Server) load(w http.ResponseWriter, r *http.Request) {
	scenario := ""
	if isJSON(r.Header.Get("Content-Type")) {
		body, _ := io.ReadAll(r.Body)
		if len(strings.TrimSpace(string(body))) > 0 {
			v, err := jsonv.Parse(string(body))
			o, isObj := v.(*jsonv.Object)
			if err != nil || !(isObj || isArray(v)) {
				sendError(w, r, http.StatusBadRequest, "Bad Request")
				return
			}
			if isObj {
				scenario = jsonv.ToString(o.Value("scenario"))
			} else {
				scenario = "undefined"
			}
		} else {
			scenario = "undefined"
		}
	} else {
		scenario = "undefined"
	}
	fixtures, ok := s.opts.Fixtures[scenario]
	if !ok {
		sendJSON(w, r, http.StatusBadRequest, jsonv.FromPairs(jsonv.Pair{Key: "error", Value: fmt.Sprintf("Scenario %q not found", scenario)}))
		return
	}
	id := s.opts.newID()
	m := NewMock(fixtures, s.additions(id))
	s.mu.Lock()
	s.loaded[id] = &loaded{mock: m, timer: time.AfterFunc(s.opts.TTL, func() {
		s.opts.Logf("Deleted fixtures %q (%d pending)", id, len(m.Pending()))
		s.remove(id)
	})}
	s.mu.Unlock()
	host := "api.github.com"
	if len(fixtures) > 0 {
		if u, err := url.Parse(fixtures[0].Scope); err == nil {
			host = u.Hostname()
		}
	}
	href := s.opts.FixturesURL
	if base, err := url.Parse(s.opts.FixturesURL); err == nil {
		if ref, err := base.Parse(host + "/" + id); err == nil {
			href = ref.String()
		}
	}
	sendJSON(w, r, http.StatusCreated, jsonv.FromPairs(jsonv.Pair{Key: "id", Value: id}, jsonv.Pair{Key: "url", Value: href}))
}

func isArray(v any) bool { _, ok := v.([]any); return ok }

func isJSON(ct string) bool {
	mt := strings.ToLower(strings.TrimSpace(strings.Split(ct, ";")[0]))
	return mt == "application/json" || strings.HasSuffix(mt, "+json")
}

// proxy plays the next fixture of the loaded scenario id.
func (s *Server) proxy(w http.ResponseWriter, r *http.Request, host, id, rest string) {
	if r.Header.Get("Accept") == "" {
		sendJSON(w, r, http.StatusBadRequest, jsonv.FromPairs(jsonv.Pair{Key: "error", Value: "Accept header required"}))
		return
	}
	m := s.get(id)
	if m == nil {
		sendJSON(w, r, http.StatusNotFound, jsonv.FromPairs(jsonv.Pair{Key: "error", Value: fmt.Sprintf("Fixture %q not found", id)}))
		return
	}
	pending := m.Pending()
	next := pending[0]
	method, target, _ := strings.Cut(next, " ")
	nextPath := target
	if u, err := url.Parse(target); err == nil {
		nextPath = u.Path
	}
	if r.Method != method || rest != nextPath {
		list := make([]any, len(pending))
		for i, p := range pending {
			list[i] = p
		}
		sendJSON(w, r, http.StatusNotFound, jsonv.FromPairs(
			jsonv.Pair{Key: "error", Value: fmt.Sprintf("%s %s does not match next fixture: %s %s", r.Method, rest, method, nextPath)},
			jsonv.Pair{Key: "detail", Value: jsonv.FromPairs(jsonv.Pair{Key: "pending", Value: list})},
		))
		return
	}
	origin := "https://fixtures-" + id + "." + host + ":443"
	if u, err := url.Parse(target); err == nil {
		origin = normalizeOrigin(u.Scheme + "://" + u.Host)
	}
	req, err := readRequest(r, origin)
	if err != nil {
		return
	}
	req.path = rest
	if r.URL.RawQuery != "" {
		req.path += "?" + r.URL.RawQuery
	}
	it := m.take(req)
	if it == nil {
		s.noMatch(w, req, origin)
		return
	}
	status, headers, body := it.reply()
	for _, kv := range headers {
		k := http.CanonicalHeaderKey(kv[0])
		if k == "Connection" || k == "Date" {
			continue
		}
		w.Header().Del(k)
	}
	for _, kv := range headers {
		k := http.CanonicalHeaderKey(kv[0])
		if k == "Connection" || k == "Date" {
			continue
		}
		w.Header().Add(k, kv[1])
	}
	w.WriteHeader(status)
	_, _ = w.Write(body)
	if m.IsDone() {
		s.remove(id)
		s.opts.Logf("Fixtures %q completed", id)
	}
}

// noMatch is the proxy's answer to nock's "No match for request" error.
func (s *Server) noMatch(w http.ResponseWriter, req *request, origin string) {
	headers := jsonv.NewObject()
	keys := make([]string, 0, len(req.headers))
	for k := range req.headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	headers.Set("host", hostOf(origin))
	for _, k := range keys {
		headers.Set(strings.ToLower(k), strings.Join(req.headers[k], ", "))
	}
	u, _ := url.Parse(origin)
	expected := jsonv.FromPairs(
		jsonv.Pair{Key: "method", Value: req.method},
		jsonv.Pair{Key: "url", Value: u.Scheme + "://" + hostOf(origin) + req.path},
		jsonv.Pair{Key: "headers", Value: headers},
	)
	if req.body != "" {
		expected.Set("body", req.body)
	}
	out, _ := jsonv.StringifyIndent(jsonv.FromPairs(
		jsonv.Pair{Key: "error", Value: "Nock: No match for request"},
		jsonv.Pair{Key: "detail", Value: jsonv.FromPairs(jsonv.Pair{Key: "expected", Value: expected})},
	), "  ")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	_, _ = io.WriteString(w, out+"\n")
}

// sendJSON is express's response.status(...).json(...): JSON.stringify, a weak ETag,
// Content-Length.
func sendJSON(w http.ResponseWriter, r *http.Request, status int, v any) {
	body, _ := jsonv.Stringify(v)
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Content-Length", strconv.Itoa(len(body)))
	h.Set("ETag", etag(body))
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, body)
	}
}

// etag is express's weak ETag: W/"<length in hex>-<first 27 characters of the base64
// SHA-1>".
func etag(body string) string {
	sum := sha1.Sum([]byte(body))
	return fmt.Sprintf(`W/"%x-%s"`, len(body), base64.StdEncoding.EncodeToString(sum[:])[:27])
}

// sendError is finalhandler's HTML page.
func sendError(w http.ResponseWriter, r *http.Request, status int, message string) {
	body := "<!DOCTYPE html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n<title>Error</title>\n</head>\n<body>\n<pre>" +
		strings.ReplaceAll(html.EscapeString(message), "&#34;", "&quot;") + "</pre>\n</body>\n</html>\n"
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, body)
	}
}

func notFound(w http.ResponseWriter, r *http.Request) {
	sendError(w, r, http.StatusNotFound, "Cannot "+r.Method+" "+r.URL.EscapedPath())
}
