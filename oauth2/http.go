package oauth2

// The HTTP layer of oauth2-mock-server: body and query parsing, responses, errors,
// routing (oauth2-service.http.ts).

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"mock/internal/jsonv"
	"mock/internal/whatwg"
)

// AssertionError is a bad request: it answers 400 with its message.
type AssertionError struct{ Message string }

func (e *AssertionError) Error() string { return e.Message }

func assertion(format string, args ...any) *AssertionError {
	return &AssertionError{Message: fmt.Sprintf(format, args...)}
}

// URL is a WHATWG URL (as JavaScript's URL), for redirects hooks can change.
type URL struct{ u *whatwg.URL }

// ParseURL parses an absolute URL.
func ParseURL(s string) (*URL, error) {
	u, err := whatwg.ParseString(s, "")
	if err != nil {
		return nil, &TypeError{Message: "Invalid URL"}
	}
	return &URL{u}, nil
}

// Href is the serialized URL.
func (u *URL) Href() string { return u.u.Href() }

// String is Href.
func (u *URL) String() string { return u.Href() }

// SetHref replaces the URL.
func (u *URL) SetHref(s string) error {
	p, err := ParseURL(s)
	if err != nil {
		return err
	}
	u.u = p.u
	return nil
}

// SetProtocol is the protocol setter (between special schemes such as http and https).
func (u *URL) SetProtocol(p string) {
	p = strings.ToLower(strings.TrimSuffix(p, ":"))
	if p == u.u.Scheme {
		return
	}
	if n, err := whatwg.ParseString(p+"://h", ""); err == nil && n.Special() == u.u.Special() {
		_, oldPort := portOf(u.u.Scheme), u.u.Port
		u.u.Scheme = p
		if oldPort == portOf(p) {
			u.u.Port = -1
		}
	}
}

func portOf(scheme string) int {
	switch scheme {
	case "http", "ws":
		return 80
	case "https", "wss":
		return 443
	case "ftp":
		return 21
	}
	return -1
}

// SetHostname is the hostname setter.
func (u *URL) SetHostname(h string) {
	if n, err := whatwg.ParseString(u.u.Scheme+"://"+h, ""); err == nil && n.Host != nil {
		u.u.Host = n.Host
	}
}

// SetPathname is the pathname setter.
func (u *URL) SetPathname(p string) {
	if u.u.Opaque {
		return
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	if n, err := whatwg.ParseString(u.u.Scheme+"://h"+p, ""); err == nil {
		u.u.Path = n.Path
	}
}

// Params are the query parameters (url.searchParams), in order.
func (u *URL) Params() [][2]string {
	q := u.u.Search()
	if q != "" {
		q = q[1:]
	}
	return whatwg.ParseURLEncoded(q)
}

// Param returns the first value of a query parameter.
func (u *URL) Param(name string) (string, bool) { return u.u.SearchParam(name) }

// SetParam is url.searchParams.set(name, value).
func (u *URL) SetParam(name, value string) {
	params := u.Params()
	var out [][2]string
	found := false
	for _, p := range params {
		if p[0] != name {
			out = append(out, p)
			continue
		}
		if !found {
			out = append(out, [2]string{name, value})
			found = true
		}
	}
	if !found {
		out = append(out, [2]string{name, value})
	}
	u.setParams(out)
}

// DeleteParam is url.searchParams.delete(name).
func (u *URL) DeleteParam(name string) {
	var out [][2]string
	for _, p := range u.Params() {
		if p[0] != name {
			out = append(out, p)
		}
	}
	u.setParams(out)
}

func (u *URL) setParams(params [][2]string) {
	var b strings.Builder
	for i, p := range params {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(formEncode(p[0]))
		b.WriteByte('=')
		b.WriteString(formEncode(p[1]))
	}
	if b.Len() == 0 {
		u.u.Query = nil
		return
	}
	s := b.String()
	u.u.Query = &s
}

// formEncode is the application/x-www-form-urlencoded byte serializer.
func formEncode(s string) string {
	parts := strings.Split(s, " ")
	for i, p := range parts {
		parts[i] = whatwg.PercentEncodeString(p, whatwg.IsFormURLEncodedPercentEncode)
	}
	return strings.Join(parts, "+")
}

// TypeError is a JavaScript TypeError (answered with 500, as an unexpected error).
type TypeError struct{ Message string }

func (e *TypeError) Error() string { return e.Message }

// normalizePath keeps the path of a URL, without a trailing slash.
func normalizePath(path string) string {
	pathname := "/"
	if u, err := whatwg.ParseString(path, "http://localhost"); err == nil {
		pathname = u.Pathname()
	}
	if len(pathname) > 1 && strings.HasSuffix(pathname, "/") {
		return pathname[:len(pathname)-1]
	}
	return pathname
}

// urlCombine joins a base URL and a path.
func urlCombine(base, path string) string {
	return strings.TrimSuffix(base, "/") + path
}

// searchParamsToObject is urlSearchParamsToRecord: repeated names become arrays.
func searchParamsToObject(params [][2]string) *Object {
	o := &Object{}
	for _, p := range params {
		existing, ok := o.Get(p[0])
		if !ok {
			o.Set(p[0], p[1])
			continue
		}
		if arr, isArr := existing.([]any); isArr {
			o.Set(p[0], append(arr, p[1]))
			continue
		}
		o.Set(p[0], []any{existing, p[1]})
	}
	return o
}

// parseBody reads a form or JSON body; other bodies are nil (undefined).
func parseBody(r *http.Request) (any, error) {
	contentType := r.Header.Get("Content-Type")
	var raw []byte
	if r.Body != nil {
		raw, _ = io.ReadAll(r.Body)
	}
	switch {
	case strings.Contains(contentType, "application/x-www-form-urlencoded"):
		return searchParamsToObject(whatwg.ParseURLEncoded(strings.ToValidUTF8(string(raw), "�"))), nil
	case strings.Contains(contentType, "application/json"):
		v, err := jsonv.Parse(strings.ToValidUTF8(string(raw), "�"))
		if err != nil {
			return nil, &AssertionError{Message: "Malformed JSON payload"}
		}
		switch v.(type) {
		case *Object, []any:
			return v, nil
		}
		return nil, &AssertionError{Message: "Invalid JSON body: expected an object or array"}
	}
	return nil, nil
}

func parseQuery(r *http.Request) *Object {
	u, err := whatwg.ParseString(requestURI(r), "http://localhost")
	if err != nil {
		return &Object{}
	}
	q := u.Search()
	if q != "" {
		q = q[1:]
	}
	return searchParamsToObject(whatwg.ParseURLEncoded(q))
}

// Request is a request with its parsed body (a form or JSON body; nil otherwise) and
// query (repeated names have []any values).
type Request struct {
	*http.Request
	ParsedBody any
	Query      *Object
}

// ResponseWriter writes a response once.
type ResponseWriter struct {
	http.ResponseWriter
	ended   bool
	started bool
}

// WriteHeader sends the status.
func (w *ResponseWriter) WriteHeader(code int) {
	w.started = true
	w.ResponseWriter.WriteHeader(code)
}

// Write writes the body.
func (w *ResponseWriter) Write(b []byte) (int, error) {
	w.started = true
	return w.ResponseWriter.Write(b)
}

func (w *ResponseWriter) ensureWriteable() {
	if w.ended {
		panic(errors.New("Invalid response state: response already sent"))
	}
}

func (w *ResponseWriter) end(status int, body string) {
	w.ensureWriteable()
	w.ended = true
	w.WriteHeader(status)
	if body != "" && status != http.StatusNoContent && status != http.StatusNotModified {
		_, _ = io.WriteString(w, body)
	}
}

// SendJSON answers with a JSON body (JSON.stringify of body).
func (w *ResponseWriter) SendJSON(body any, status int) {
	w.sendJSON(body, status, "application/json; charset=utf-8")
}

func (w *ResponseWriter) sendJSON(body any, status int, contentType string) {
	w.ensureWriteable()
	content, ok := jsonv.Stringify(toJSONValue(body))
	if !ok {
		content = ""
	}
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Content-Length", strconv.Itoa(len(content)))
	w.end(status, content)
}

// SendRedirect answers 302 with a Location.
func (w *ResponseWriter) SendRedirect(location string) {
	w.ensureWriteable()
	w.Header().Set("Location", location)
	w.Header().Set("Content-Length", "0")
	w.end(http.StatusFound, "")
}

// SendEmpty answers without a body.
func (w *ResponseWriter) SendEmpty(status int) {
	w.ensureWriteable()
	if status != http.StatusNoContent && status != http.StatusNotModified {
		w.Header().Set("Content-Length", "0")
	}
	w.end(status, "")
}

// SendText answers with a text/plain body.
func (w *ResponseWriter) SendText(body string, status int) {
	w.ensureWriteable()
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.end(status, body)
}

// toJSONValue converts Go values (numbers, maps, slices, structs), also inside objects
// and arrays, for JSON.stringify.
func toJSONValue(v any) any {
	switch x := v.(type) {
	case nil, bool, float64, string, jsonv.Undefined:
		return v
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case *Object:
		o := &Object{}
		for _, k := range x.Keys() {
			o.Set(k, toJSONValue(x.Value(k)))
		}
		return o
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = toJSONValue(e)
		}
		return out
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	out, err := jsonv.Parse(string(b))
	if err != nil {
		return nil
	}
	return out
}

// errorHandler answers a failure with problem details: 400 for an AssertionError, 500
// otherwise.
func errorHandler(err error, w *ResponseWriter) {
	status := http.StatusInternalServerError
	body := jsonv.FromPairs(
		jsonv.Pair{Key: "type", Value: "https://tools.ietf.org/html/rfc9110#section-15.6.1"},
		jsonv.Pair{Key: "title", Value: "Internal Server Error"},
		jsonv.Pair{Key: "detail", Value: "Most certainly a bug in the library code. Check the logs for more details and report this to the maintainers."},
	)
	var ae *AssertionError
	if errors.As(err, &ae) {
		status = http.StatusBadRequest
		body.Set("type", "https://tools.ietf.org/html/rfc9110#section-15.5.1")
		body.Set("title", "Bad Request")
		body.Set("detail", ae.Message)
	}
	w.sendJSON(body, status, "application/problem+json; charset=utf-8")
}

func applyCorsHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	h.Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
}

// basicAuth is the basic-auth module's parse: the user name, if any.
func basicAuth(header string) (name string, ok bool) {
	s := strings.TrimLeft(header, " ")
	if len(s) < 6 || !strings.EqualFold(s[:5], "basic") || s[5] != ' ' {
		return "", false
	}
	s = strings.TrimLeft(s[5:], " ")
	s = strings.TrimRight(s, " ")
	if s == "" {
		return "", false
	}
	i := 0
	for i < len(s) && strings.IndexByte("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789._~+/-", s[i]) >= 0 {
		i++
	}
	if i == 0 {
		return "", false
	}
	for j := i; j < len(s); j++ {
		if s[j] != '=' {
			return "", false
		}
	}
	decoded := strings.ToValidUTF8(string(nodeBase64(s[:i])), "�")
	k := strings.IndexByte(decoded, ':')
	if k < 0 {
		return "", false
	}
	return decoded[:k], true
}

// nodeBase64 is Buffer.from(s, 'base64'): both alphabets, other characters skipped.
func nodeBase64(s string) []byte {
	var out []byte
	var acc, bits uint
	for i := 0; i < len(s); i++ {
		c := s[i]
		var v byte
		switch {
		case c >= 'A' && c <= 'Z':
			v = c - 'A'
		case c >= 'a' && c <= 'z':
			v = c - 'a' + 26
		case c >= '0' && c <= '9':
			v = c - '0' + 52
		case c == '+' || c == '-':
			v = 62
		case c == '/' || c == '_':
			v = 63
		case c == '=':
			return out
		default:
			continue
		}
		acc = acc<<6 | uint(v)
		bits += 6
		if bits >= 8 {
			bits -= 8
			out = append(out, byte(acc>>bits))
			acc &= 1<<bits - 1
		}
	}
	return out
}
