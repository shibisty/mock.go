package postman

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"faker"

	"mock/internal/jsf"
	"mock/internal/jsonv"
	"mock/openapi"
	"mock/postman/internal/sdk"
)

// This file is the Postman mock server: it answers a request with the collection's saved
// example that matches it best, following the matching algorithm Postman documents for
// mock servers created from a collection
// (https://learning.postman.com/docs/design-apis/mock-apis/mock-servers/matching-algorithm),
// and fills the example's response with variables and template helpers as Postman's
// "dynamic responses" do. Postman's mock service is not open source, so where the
// documentation gives no number or rule, mock's choice is noted in a comment (and in
// README.md).

// Mode is how NewMock answers requests.
type Mode int

const (
	// ModePostman answers with saved examples, as a Postman mock server.
	ModePostman Mode = iota
	// ModePrism answers as `prism mock <collection>`: the collection is turned into an
	// API description (requests, parameters, examples and JSON schemas of examples) and
	// served by the OpenAPI engine (mock/openapi), with validation and dynamic data.
	ModePrism
)

// MockOptions configure NewMock.
type MockOptions struct {
	Mode Mode

	// Environment holds environment variables: they take precedence over the
	// collection's variables of the same name (ModePostman).
	Environment map[string]string
	// MatchBody removes examples whose request body differs from the request's, as the
	// mock server's "Request body" matching setting; the x-mock-match-request-body
	// request header overrides it (ModePostman).
	MatchBody bool
	// MatchHeaders names request headers whose values examples must match, as the mock
	// server's "Headers" matching setting; the x-mock-match-request-headers request
	// header (a comma-separated list) overrides it (ModePostman).
	MatchHeaders []string
	// Delay waits before every response, as the mock server's fixed network delay.
	Delay time.Duration
	// NoCORS turns off the CORS headers Postman's mock servers send.
	NoCORS bool
	// Seed makes dynamic variables ({{$randomFullName}} ...) repeat from run to run.
	Seed string
	// Now is the clock of {{$timestamp}} and {{$isoTimestamp}} (nil: time.Now).
	Now func() time.Time

	// Prism configures ModePrism.
	Prism openapi.Options
}

// NewMock mocks a collection. In ModePostman the result is a *Mock; in ModePrism an
// *openapi.Mock.
func NewMock(c *Collection, opts MockOptions) (http.Handler, error) {
	switch opts.Mode {
	case ModePostman:
		return NewPostmanMock(c, opts)
	case ModePrism:
		return openapi.New(c.JSON(), opts.Prism)
	}
	return nil, fmt.Errorf("postman: unknown mode %d", opts.Mode)
}

// Mock is a Postman mock server for a collection (ModePostman).
type Mock struct {
	examples []*example
	opts     MockOptions

	mu  sync.Mutex // guards gen
	gen *generator
}

// example is a saved example with its request, variables substituted.
type example struct {
	id, name   string
	folder     []string
	item       string
	code       int
	header     [][2]string // enabled response headers
	body       string
	language   string // _postman_previewlanguage
	method     string
	path       string // the request URL's path, unescaped
	segments   []string
	wildcards  map[int]string // segment index → variable name
	query      map[string][]string
	reqHeader  [][2]string
	reqBody    *jsonv.Object // the request's body definition (raw, urlencoded, formdata ...)
	reqHasBody bool
}

// NewPostmanMock is NewMock in ModePostman.
func NewPostmanMock(c *Collection, opts MockOptions) (*Mock, error) {
	vars := map[string]string{}
	for _, v := range collectionVariables(c.doc) {
		if _, ok := vars[v.Key]; !ok {
			vars[v.Key] = v.Value
		}
	}
	for k, v := range opts.Environment {
		vars[k] = v
	}
	m := &Mock{opts: opts}
	var walk func(group *jsonv.Object, folder []string)
	walk = func(group *jsonv.Object, folder []string) {
		items, _ := group.Value("item").([]any)
		for _, it := range items {
			item, ok := it.(*jsonv.Object)
			if !ok {
				continue
			}
			name := jsonv.ToString(item.Value("name"))
			if _, isGroup := item.Value("item").([]any); isGroup {
				walk(item, append(append([]string(nil), folder...), name))
				continue
			}
			responses, _ := item.Value("response").([]any)
			for _, r := range responses {
				resp, ok := r.(*jsonv.Object)
				if !ok {
					continue
				}
				m.examples = append(m.examples, newExample(item, resp, folder, vars))
			}
		}
	}
	walk(c.normalized(), nil)
	seed := opts.Seed
	if seed == "" {
		seed = strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(seed))
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	m.gen = &generator{f: faker.New(int64(h.Sum64() >> 1)), random: jsf.SeedRandom(seed), now: now}
	return m, nil
}

// Examples lists the examples the mock answers with: "METHOD path → code name".
func (m *Mock) Examples() []string {
	out := make([]string, len(m.examples))
	for i, e := range m.examples {
		out[i] = fmt.Sprintf("%s %s → %d %s", e.method, e.path, e.code, e.name)
	}
	return out
}

var varRe = regexp.MustCompile(`{{([^{}]*?)}}`)

// substitute is the SDK's Substitutor.parse with the collection's and the environment's
// variables: replacing repeats (variables in values) up to 19 times. Dynamic variables
// ($...) and unknown names stay: they are resolved when the mock responds.
func substitute(s string, vars map[string]string) string {
	if !strings.Contains(s, "{{") {
		return s
	}
	for i := 0; i < 19; i++ {
		replaced := false
		s = varRe.ReplaceAllStringFunc(s, func(match string) string {
			if v, ok := vars[match[2:len(match)-2]]; ok {
				replaced = true
				return v
			}
			return match
		})
		if !replaced {
			break
		}
	}
	return s
}

func substituteAll(v any, vars map[string]string) any {
	switch x := v.(type) {
	case string:
		return substitute(x, vars)
	case *jsonv.Object:
		out := jsonv.NewObject()
		for _, k := range x.Keys() {
			out.Set(k, substituteAll(x.Value(k), vars))
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = substituteAll(e, vars)
		}
		return out
	}
	return v
}

func headerPairs(v any) [][2]string {
	list, _ := v.([]any)
	var out [][2]string
	for _, e := range list {
		h, ok := e.(*jsonv.Object)
		if !ok || jsonv.Truthy(h.Value("disabled")) {
			continue
		}
		out = append(out, [2]string{jsonv.ToString(h.Value("key")), valueString(h.Value("value"))})
	}
	return out
}

func valueString(v any) string {
	if jsonv.Nullish(v) {
		return ""
	}
	return jsonv.ToString(v)
}

var wildcardRe = regexp.MustCompile(`^{{([^{}]+)}}$`)

func newExample(item, resp *jsonv.Object, folder []string, vars map[string]string) *example {
	e := &example{
		id:     valueString(resp.Value("id")),
		name:   valueString(resp.Value("name")),
		folder: folder,
		item:   valueString(item.Value("name")),
		code:   200,
	}
	if code, ok := resp.Value("code").(float64); ok {
		e.code = int(code)
	}
	resp = substituteAll(resp, vars).(*jsonv.Object)
	e.header = headerPairs(resp.Value("header"))
	e.body = valueString(resp.Value("body"))
	e.language = valueString(resp.Value("_postman_previewlanguage"))
	if hidden, ok := resp.Value("_").(*jsonv.Object); ok && e.language == "" {
		e.language = valueString(hidden.Value("postman_previewlanguage"))
	}

	req := resp.Value("originalRequest")
	if !jsonv.Truthy(req) {
		req = substituteAll(item.Value("request"), vars)
	}
	e.method = http.MethodGet
	var reqURL any
	switch r := req.(type) {
	case string:
		reqURL = r
	case *jsonv.Object:
		if m := valueString(r.Value("method")); m != "" {
			e.method = strings.ToUpper(m)
		}
		reqURL = r.Value("url")
		e.reqHeader = headerPairs(r.Value("header"))
		if b, ok := r.Value("body").(*jsonv.Object); ok {
			e.reqBody = b
			e.reqHasBody = bodyDefined(b)
		}
	}
	e.path, e.query = examplePath(reqURL)
	e.segments = strings.Split(strings.TrimPrefix(e.path, "/"), "/")
	for i, s := range e.segments {
		if m := wildcardRe.FindStringSubmatch(s); m != nil {
			if e.wildcards == nil {
				e.wildcards = map[int]string{}
			}
			e.wildcards[i] = strings.TrimSpace(m[1])
		}
	}
	return e
}

// examplePath is the path (path variables resolved, unescaped) and the enabled query
// parameters of an example's request URL.
func examplePath(u any) (string, map[string][]string) {
	var obj *jsonv.Object
	switch x := u.(type) {
	case string:
		obj = sdk.URLParse(x)
	case *jsonv.Object:
		obj = x.Clone()
	default:
		return "/", nil
	}
	query := map[string][]string{}
	if q, ok := obj.Value("query").([]any); ok {
		for _, p := range q {
			po, ok := p.(*jsonv.Object)
			if !ok || jsonv.Truthy(po.Value("disabled")) || jsonv.Nullish(po.Value("key")) {
				continue
			}
			k := valueString(po.Value("key"))
			query[k] = append(query[k], valueString(po.Value("value")))
		}
	}
	obj.Delete("query")
	obj.Delete("hash")
	obj.Delete("raw")
	full := sdk.URLString(sdk.NewURL(obj))
	parsed := sdk.ParseURL(full)
	segs, _ := parsed.Value("path").([]any)
	parts := make([]string, len(segs))
	for i, s := range segs {
		p := valueString(s)
		if un, err := url.PathUnescape(p); err == nil {
			p = un
		}
		parts[i] = p
	}
	return "/" + strings.Join(parts, "/"), query
}

func bodyDefined(b *jsonv.Object) bool {
	switch valueString(b.Value("mode")) {
	case "raw":
		return valueString(b.Value("raw")) != ""
	case "urlencoded", "formdata":
		l, _ := b.Value(valueString(b.Value("mode"))).([]any)
		return len(l) > 0
	case "graphql", "file":
		return true
	}
	return false
}

// URL matching steps and their penalties, from Postman's table. Postman does not describe
// its "alphanumeric IDs" and "document distance" steps; mock's versions are idSegment and
// documentDistance.
const (
	penaltyTrailingSlash     = 5
	penaltyCase              = 10
	penaltyTrailingSlashCase = 15
	penaltyWildcards         = 20
	penaltyIDs               = 21
	penaltyTrailingSlashIDs  = 25
	penaltyDocumentDistance  = 30
)

// Scores mock adds where Postman's documentation names no number.
const (
	// paramPenaltyMax is what a request loses when none of its query parameters match an
	// example's: the score drops by paramPenaltyMax × (1 − match percentage), the match
	// percentage being Postman's matches ÷ (matches + partial matches + missing).
	paramPenaltyMax = 10
	// bodyBonus is what a matching request body adds when body matching is off.
	bodyBonus = 5
)

func trimSlash(p string) string {
	t := strings.TrimRight(p, "/")
	if t == "" {
		return "/"
	}
	return t
}

func splitPath(p string) []string { return strings.Split(strings.TrimPrefix(p, "/"), "/") }

var uuidSegRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
var idSegRe = regexp.MustCompile(`^[A-Za-z0-9_-]*[0-9][A-Za-z0-9_-]*$`)

// idSegment tells whether a path segment is an ID: a UUID, or letters, digits, _ and -
// with at least one digit (123, a1b2, user_42).
func idSegment(s string) bool { return uuidSegRe.MatchString(s) || idSegRe.MatchString(s) }

func matchIDs(req, ex []string) bool {
	if len(req) != len(ex) {
		return false
	}
	for i := range req {
		if req[i] != ex[i] && (!idSegment(req[i]) || !idSegment(ex[i])) {
			return false
		}
	}
	return true
}

var placeholderSegRe = regexp.MustCompile(`^(<[^<>]*>|\{[^{}]*\}|:.+|\{\{.*\}\})$`)

// documentDistance is mock's "document distance" step: paths with the same number of
// segments, at most half of them different (case ignored), and each difference a value
// in place of a placeholder — the example's segment is one (<long>, {id}, :id) or the
// request's is an ID (/pets/123 for an example saved as /pets/<long> or /pets/string).
func documentDistance(req, ex []string) bool {
	if len(req) != len(ex) || len(req) == 0 {
		return false
	}
	diff := 0
	for i := range req {
		if strings.EqualFold(req[i], ex[i]) {
			continue
		}
		if !placeholderSegRe.MatchString(ex[i]) && !idSegment(req[i]) {
			return false
		}
		diff++
	}
	return diff*2 <= len(req)
}

// urlPenalty runs the URL matching steps in order and stops at the first that matches.
func (e *example) urlPenalty(path string) (penalty int, captures map[string]string, ok bool) {
	switch {
	case path == e.path:
		return 0, nil, true
	case trimSlash(path) == trimSlash(e.path):
		return penaltyTrailingSlash, nil, true
	case strings.EqualFold(path, e.path):
		return penaltyCase, nil, true
	case strings.EqualFold(trimSlash(path), trimSlash(e.path)):
		return penaltyTrailingSlashCase, nil, true
	}
	reqSegs, exSegs := splitPath(trimSlash(path)), splitPath(trimSlash(e.path))
	if len(e.wildcards) > 0 && len(reqSegs) == len(exSegs) {
		caps := map[string]string{}
		match := true
		for i := range reqSegs {
			if name, ok := e.wildcards[i]; ok {
				caps[name] = reqSegs[i]
				continue
			}
			if reqSegs[i] != exSegs[i] {
				match = false
				break
			}
		}
		if match {
			return penaltyWildcards, caps, true
		}
	}
	switch {
	case matchIDs(splitPath(path), splitPath(e.path)):
		return penaltyIDs, nil, true
	case matchIDs(reqSegs, exSegs):
		return penaltyTrailingSlashIDs, nil, true
	case documentDistance(reqSegs, exSegs):
		return penaltyDocumentDistance, nil, true
	}
	return 0, nil, false
}

// paramPenalty compares the query parameters: a key with the same values in both is a
// match, with other values a partial match, in one only a missing parameter.
func (e *example) paramPenalty(query url.Values) int {
	matches, total := 0, 0
	for k, vals := range e.query {
		total++
		got, ok := query[k]
		if ok && strings.Join(got, "\x00") == strings.Join(vals, "\x00") {
			matches++
		}
	}
	for k := range query {
		if _, ok := e.query[k]; !ok {
			total++
		}
	}
	if total == 0 {
		return 0
	}
	return int(math.Round(paramPenaltyMax * (1 - float64(matches)/float64(total))))
}

func (e *example) headerValue(list [][2]string, name string) (string, bool) {
	for _, h := range list {
		if strings.EqualFold(h[0], name) {
			return h[1], true
		}
	}
	return "", false
}

// headersMatch compares the named headers, names case-insensitively.
func (e *example) headersMatch(r *http.Request, names []string) bool {
	for _, n := range names {
		want, ok := e.headerValue(e.reqHeader, n)
		got := r.Header.Values(n)
		if !ok && len(got) == 0 {
			continue
		}
		if !ok || strings.Join(got, ", ") != want {
			return false
		}
	}
	return true
}

func mediaType(ct string) string {
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return strings.ToLower(strings.TrimSpace(strings.Split(ct, ";")[0]))
	}
	return mt
}

// bodyMatches compares the request's body with the example's request body.
func (e *example) bodyMatches(r *http.Request, body []byte) bool {
	if !e.reqHasBody {
		return len(bytes.TrimSpace(body)) == 0
	}
	switch valueString(e.reqBody.Value("mode")) {
	case "raw":
		return rawEqual(valueString(e.reqBody.Value("raw")), string(body))
	case "urlencoded":
		got, err := url.ParseQuery(string(body))
		if err != nil {
			return false
		}
		return formEqual(formPairs(e.reqBody.Value("urlencoded")), got)
	case "formdata":
		got := parseMultipart(r, body)
		return got != nil && formEqual(formPairs(e.reqBody.Value("formdata")), got)
	case "graphql":
		gql, _ := e.reqBody.Value("graphql").(*jsonv.Object)
		if gql == nil {
			return false
		}
		v, err := jsonv.Parse(string(body))
		got, ok := v.(*jsonv.Object)
		if err != nil || !ok {
			return false
		}
		if strings.TrimSpace(valueString(gql.Value("query"))) != strings.TrimSpace(valueString(got.Value("query"))) {
			return false
		}
		want := valueString(gql.Value("variables"))
		if strings.TrimSpace(want) == "" {
			return jsonv.Nullish(got.Value("variables")) || isEmptyObject(got.Value("variables"))
		}
		wv, err := jsonv.Parse(want)
		return err == nil && jsonv.Equal(wv, got.Value("variables"))
	}
	return false
}

func isEmptyObject(v any) bool {
	o, ok := v.(*jsonv.Object)
	return ok && o.Len() == 0
}

// rawEqual compares raw bodies: as JSON values when both are JSON, else as text with the
// surrounding white space ignored.
func rawEqual(want, got string) bool {
	wv, werr := jsonv.Parse(want)
	gv, gerr := jsonv.Parse(got)
	if werr == nil && gerr == nil {
		return jsonEqual(wv, gv)
	}
	return strings.TrimSpace(want) == strings.TrimSpace(got)
}

// jsonEqual compares JSON values; object keys in any order.
func jsonEqual(a, b any) bool {
	switch x := a.(type) {
	case *jsonv.Object:
		y, ok := b.(*jsonv.Object)
		if !ok || x.Len() != y.Len() {
			return false
		}
		for _, k := range x.Keys() {
			yv, ok := y.Get(k)
			if !ok || !jsonEqual(x.Value(k), yv) {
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
			if !jsonEqual(x[i], y[i]) {
				return false
			}
		}
		return true
	}
	return jsonv.Equal(a, b)
}

func formPairs(v any) url.Values {
	out := url.Values{}
	list, _ := v.([]any)
	for _, e := range list {
		p, ok := e.(*jsonv.Object)
		if !ok || jsonv.Truthy(p.Value("disabled")) {
			continue
		}
		key := valueString(p.Value("key"))
		if valueString(p.Value("type")) == "file" {
			out[key] = append(out[key], "\x00file")
			continue
		}
		out.Add(key, valueString(p.Value("value")))
	}
	return out
}

// formEqual compares form fields as multisets of key=value (files by name only).
func formEqual(want, got url.Values) bool {
	if len(want) != len(got) {
		return false
	}
	for k, wv := range want {
		gv := got[k]
		if len(gv) != len(wv) {
			return false
		}
		a := append([]string(nil), wv...)
		b := append([]string(nil), gv...)
		sort.Strings(a)
		sort.Strings(b)
		for i := range a {
			if a[i] != b[i] && a[i] != "\x00file" {
				return false
			}
		}
	}
	return true
}

func parseMultipart(r *http.Request, body []byte) url.Values {
	_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || params["boundary"] == "" {
		return nil
	}
	mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	out := url.Values{}
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			return out
		}
		if err != nil {
			return nil
		}
		data, _ := io.ReadAll(part)
		if part.FileName() != "" {
			out.Add(part.FormName(), "\x00file")
			continue
		}
		out.Add(part.FormName(), string(data))
	}
}

// candidate is an example being scored.
type candidate struct {
	e        *example
	score    int
	captures map[string]string
}

var errNotFound = errors.New("not found")

// match runs the matching algorithm for a request.
func (m *Mock) match(r *http.Request, body []byte) (*candidate, error) {
	// 2. Filter by HTTP method.
	var list []*example
	for _, e := range m.examples {
		if e.method == r.Method {
			list = append(list, e)
		}
	}
	// 3. Filter by custom headers: x-mock-response-code, then -id, then -name.
	if code := r.Header.Get("x-mock-response-code"); code != "" {
		n, _ := strconv.Atoi(strings.TrimSpace(code))
		list = filter(list, func(e *example) bool { return e.code == n })
	}
	selected := false
	if id := r.Header.Get("x-mock-response-id"); id != "" {
		// A response's UID is <owner>-<id>; the bare id is accepted too.
		list = filter(list, func(e *example) bool {
			return e.id != "" && (id == e.id || strings.HasSuffix(id, "-"+e.id))
		})
		if len(list) == 0 {
			return nil, errNotFound
		}
		selected = true
	} else if name := r.Header.Get("x-mock-response-name"); name != "" {
		list = filter(list, func(e *example) bool { return e.name == name })
		if len(list) == 0 {
			return nil, errNotFound
		}
		selected = true
	}
	// 4. Filter by URL: start at 100, lose the first matching step's penalty.
	var cands []*candidate
	for _, e := range list {
		if p, caps, ok := e.urlPenalty(r.URL.Path); ok {
			cands = append(cands, &candidate{e: e, score: 100 - p, captures: caps})
		}
	}
	if len(cands) == 0 {
		if !selected {
			return nil, errNotFound
		}
		// Examples chosen by name or ID are returned even when the URL differs (the
		// documented behavior); when several are chosen, the URL only ranks them.
		for _, e := range list {
			cands = append(cands, &candidate{e: e, score: 0})
		}
	}
	// 5. Parameters.
	query := r.URL.Query()
	for _, c := range cands {
		c.score -= c.e.paramPenalty(query)
	}
	// 6. Headers and body.
	matchHeaders := m.opts.MatchHeaders
	if v, ok := r.Header["X-Mock-Match-Request-Headers"]; ok {
		matchHeaders = nil
		for _, n := range strings.Split(strings.Join(v, ","), ",") {
			if n = strings.TrimSpace(n); n != "" && !strings.EqualFold(n, "false") && !strings.EqualFold(n, "true") {
				matchHeaders = append(matchHeaders, n)
			}
		}
	}
	matchBody := m.opts.MatchBody
	if v := r.Header.Get("x-mock-match-request-body"); v != "" {
		matchBody = strings.EqualFold(strings.TrimSpace(v), "true")
	}
	if len(matchHeaders) > 0 {
		cands = filterCands(cands, func(c *candidate) bool { return c.e.headersMatch(r, matchHeaders) })
	}
	if matchBody {
		reqType := mediaType(r.Header.Get("Content-Type"))
		cands = filterCands(cands, func(c *candidate) bool {
			if len(body) > 0 || c.e.reqHasBody {
				ct, ok := c.e.headerValue(c.e.reqHeader, "Content-Type")
				if !ok || mediaType(ct) != reqType {
					return false
				}
			}
			return c.e.bodyMatches(r, body)
		})
	} else if len(body) > 0 {
		for _, c := range cands {
			if c.e.bodyMatches(r, body) {
				c.score += bodyBonus
			}
		}
	}
	if len(cands) == 0 {
		return nil, errNotFound
	}
	// 7. The highest score; ties sorted by ID, the first with status 200, else the first.
	best := cands[0].score
	for _, c := range cands {
		if c.score > best {
			best = c.score
		}
	}
	top := filterCands(cands, func(c *candidate) bool { return c.score == best })
	sort.SliceStable(top, func(i, j int) bool { return top[i].e.id < top[j].e.id })
	for _, c := range top {
		if c.e.code == http.StatusOK {
			return c, nil
		}
	}
	return top[0], nil
}

func filter(list []*example, keep func(*example) bool) []*example {
	var out []*example
	for _, e := range list {
		if keep(e) {
			out = append(out, e)
		}
	}
	return out
}

func filterCands(list []*candidate, keep func(*candidate) bool) []*candidate {
	var out []*candidate
	for _, c := range list {
		if keep(c) {
			out = append(out, c)
		}
	}
	return out
}

// notFound is the body of Postman's mockRequestNotFoundError.
const notFound = `{"error":{"name":"mockRequestNotFoundError","message":"Double check your method and the request path and try again.","header":"No matching requests"}}`

var hopHeaders = map[string]bool{"content-length": true, "transfer-encoding": true, "connection": true}

// ServeHTTP implements http.Handler.
func (m *Mock) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !m.opts.NoCORS {
		origin := r.Header.Get("Origin")
		if origin == "" {
			origin = "*"
		} else {
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Add("Vary", "Origin")
		}
		w.Header().Set("Access-Control-Allow-Origin", origin)
		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			w.Header().Set("Access-Control-Allow-Methods", "GET,HEAD,PUT,PATCH,POST,DELETE")
			if h := r.Header.Get("Access-Control-Request-Headers"); h != "" {
				w.Header().Set("Access-Control-Allow-Headers", h)
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	var body []byte
	if r.Body != nil {
		body, _ = io.ReadAll(r.Body)
	}
	if m.opts.Delay > 0 {
		t := time.NewTimer(m.opts.Delay)
		select {
		case <-t.C:
		case <-r.Context().Done():
			t.Stop()
			return
		}
	}
	c, err := m.match(r, body)
	if err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, notFound)
		return
	}
	ctx := &templateContext{r: r, body: body, captures: c.captures}
	m.mu.Lock()
	defer m.mu.Unlock()
	hasType := false
	for _, h := range c.e.header {
		if hopHeaders[strings.ToLower(h[0])] {
			continue
		}
		if strings.EqualFold(h[0], "Content-Type") {
			hasType = true
		}
		w.Header().Add(h[0], m.render(h[1], ctx))
	}
	if !hasType {
		if ct := previewType[c.e.language]; ct != "" {
			w.Header().Set("Content-Type", ct)
		}
	}
	w.WriteHeader(c.e.code)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, m.render(c.e.body, ctx))
	}
}

var previewType = map[string]string{
	"json": "application/json; charset=utf-8",
	"xml":  "application/xml; charset=utf-8",
	"html": "text/html; charset=utf-8",
	"text": "text/plain; charset=utf-8",
}

// templateContext is the request a response is rendered for.
type templateContext struct {
	r        *http.Request
	body     []byte
	captures map[string]string
}

var helperRe = regexp.MustCompile(`^\s*\$(body|queryParams|pathSegments|headers)((?:\s+'(?:\\.|[^'\\])*')*)\s*$`)
var helperArgRe = regexp.MustCompile(`'((?:\\.|[^'\\])*)'`)

// render fills a response's text: template helpers ({{$body 'a.b' 'default'}}), wildcard
// variables captured from the URL ({{userId}}) and dynamic variables ({{$randomFullName}}).
// Postman leaves what it cannot resolve as it is.
func (m *Mock) render(s string, ctx *templateContext) string {
	if !strings.Contains(s, "{{") {
		return s
	}
	return varRe.ReplaceAllStringFunc(s, func(match string) string {
		token := match[2 : len(match)-2]
		if h := helperRe.FindStringSubmatch(token); h != nil {
			var args []string
			for _, a := range helperArgRe.FindAllStringSubmatch(h[2], -1) {
				args = append(args, a[1])
			}
			if v, ok := ctx.helper(h[1], args); ok {
				return v
			}
			return match
		}
		if v, ok := ctx.captures[token]; ok {
			return v
		}
		if gen, ok := dynamicByName[token]; ok {
			return gen(m.gen)
		}
		return match
	})
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// valueText is a helper's value in the response: strings as they are, the rest as JSON.
func valueText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	if s, ok := jsonv.Stringify(v); ok {
		return s
	}
	return ""
}

func (ctx *templateContext) helper(name string, args []string) (string, bool) {
	var key, def string
	hasKey, hasDef := len(args) > 0, len(args) > 1
	if hasKey {
		key = args[0]
	}
	if hasDef {
		def = args[1]
	}
	orDefault := func(v string, ok bool) (string, bool) {
		if !ok && hasDef {
			return def, true
		}
		return v, ok
	}
	switch name {
	case "body":
		v, ok := ctx.bodyValue()
		if !ok {
			return "", false // not a JSON or form body: the helper stays as text
		}
		if !hasKey {
			if mediaType(ctx.r.Header.Get("Content-Type")) == "application/json" {
				return string(ctx.body), true
			}
			return valueText(v), true
		}
		val, found := objectPath(v, splitObjectPath(key))
		if !found {
			return orDefault("", false)
		}
		return valueText(val), true
	case "queryParams":
		q := ctx.r.URL.Query()
		if !hasKey {
			out := map[string]any{}
			for k, vals := range q {
				if len(vals) == 1 {
					out[k] = vals[0]
				} else {
					out[k] = vals
				}
			}
			return toJSON(out), true
		}
		vals, ok := q[key]
		if !ok {
			return orDefault("", false)
		}
		if len(vals) == 1 {
			return vals[0], true
		}
		return toJSON(vals), true
	case "pathSegments":
		segs := splitPath(ctx.r.URL.Path)
		if ctx.r.URL.Path == "/" {
			segs = []string{}
		}
		if !hasKey {
			return toJSON(segs), true
		}
		i, err := strconv.Atoi(key)
		if err != nil || i < 0 || i >= len(segs) {
			return orDefault("", false)
		}
		return segs[i], true
	case "headers":
		if !hasKey {
			out := map[string]string{}
			for k, vals := range ctx.r.Header {
				out[strings.ToLower(k)] = strings.Join(vals, ", ")
			}
			return toJSON(out), true
		}
		vals := ctx.r.Header.Values(key)
		if len(vals) == 0 {
			return orDefault("", false)
		}
		joined := strings.Join(vals, ",")
		if strings.Contains(joined, ",") {
			parts := strings.Split(joined, ",")
			for i := range parts {
				parts[i] = strings.TrimSpace(parts[i])
			}
			return toJSON(parts), true
		}
		return joined, true
	}
	return "", false
}

// bodyValue is the request body for $body: JSON, URL-encoded or multipart form data.
func (ctx *templateContext) bodyValue() (any, bool) {
	switch mediaType(ctx.r.Header.Get("Content-Type")) {
	case "application/json":
		v, err := jsonv.Parse(string(ctx.body))
		return v, err == nil
	case "application/x-www-form-urlencoded":
		q, err := url.ParseQuery(string(ctx.body))
		if err != nil {
			return nil, false
		}
		return formObject(q), true
	case "multipart/form-data":
		f := parseMultipart(ctx.r, ctx.body)
		if f == nil {
			return nil, false
		}
		return formObject(f), true
	}
	return nil, false
}

func formObject(q url.Values) *jsonv.Object {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := jsonv.NewObject()
	for _, k := range keys {
		if len(q[k]) == 1 {
			out.Set(k, q[k][0])
			continue
		}
		list := make([]any, len(q[k]))
		for i, v := range q[k] {
			list[i] = v
		}
		out.Set(k, list)
	}
	return out
}

// splitObjectPath splits object-path syntax at dots; "\." is a dot in a key.
func splitObjectPath(p string) []string {
	var parts []string
	var cur strings.Builder
	for i := 0; i < len(p); i++ {
		switch {
		case p[i] == '\\' && i+1 < len(p):
			i++
			cur.WriteByte(p[i])
		case p[i] == '.':
			parts = append(parts, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(p[i])
		}
	}
	return append(parts, cur.String())
}

func objectPath(v any, path []string) (any, bool) {
	for _, k := range path {
		switch x := v.(type) {
		case *jsonv.Object:
			val, ok := x.Get(k)
			if !ok {
				return nil, false
			}
			v = val
		case []any:
			i, err := strconv.Atoi(k)
			if err != nil || i < 0 || i >= len(x) {
				return nil, false
			}
			v = x[i]
		default:
			return nil, false
		}
	}
	return v, true
}
