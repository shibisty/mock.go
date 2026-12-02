package openapi

import (
	"net/http"
	"sort"
	"strings"

	"mock/internal/jsonv"
)

// request is IHttpRequest as prism-http-server builds it from Node's IncomingMessage.
type request struct {
	method  string        // lower case
	path    string        // WHATWG pathname
	baseURL string        // ?__server=
	query   *jsonv.Object // name → string or []any of strings
	headers *jsonv.Object // lower-case name → string ([]any for set-cookie)
	body    any           // nil (no body), string, or a parsed JSON value
}

func (r *request) header(name string) (string, bool) {
	v, ok := r.headers.Get(name)
	if !ok {
		return "", false
	}
	switch x := v.(type) {
	case string:
		return x, true
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = jsonv.ToString(e)
		}
		return strings.Join(parts, ", "), true
	}
	return jsonv.ToString(v), true
}

// Headers whose duplicates Node discards (keeping the first), per IncomingMessage.
var nodeSingleHeaders = map[string]bool{
	"age": true, "authorization": true, "content-length": true, "content-type": true, "etag": true,
	"expires": true, "from": true, "host": true, "if-modified-since": true, "if-unmodified-since": true,
	"last-modified": true, "location": true, "max-forwards": true, "proxy-authorization": true,
	"referer": true, "retry-after": true, "server": true, "user-agent": true,
}

// nodeHeaders converts Go request headers into Node's IncomingMessage.headers.
func nodeHeaders(r *http.Request) *jsonv.Object {
	type kv struct {
		name   string
		values []string
	}
	var list []kv
	for k, v := range r.Header {
		list = append(list, kv{strings.ToLower(k), v})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].name < list[j].name })
	out := jsonv.NewObject()
	if r.Host != "" && r.Header.Get("Host") == "" {
		out.Set("host", r.Host)
	}
	for _, e := range list {
		name := e.name
		for _, v := range e.values {
			prev, seen := out.Get(name)
			switch {
			case !seen:
				if name == "set-cookie" {
					out.Set(name, []any{v})
				} else {
					out.Set(name, v)
				}
			case name == "set-cookie":
				out.Set(name, append(prev.([]any), v))
			case nodeSingleHeaders[name]:
			case name == "cookie":
				out.Set(name, prev.(string)+"; "+v)
			default:
				out.Set(name, prev.(string)+", "+v)
			}
		}
	}
	if r.ContentLength > 0 && !out.Has("content-length") {
		out.Set("content-length", jsonv.NumberString(float64(r.ContentLength)))
	}
	if len(r.TransferEncoding) > 0 && !out.Has("transfer-encoding") {
		out.Set("transfer-encoding", strings.Join(r.TransferEncoding, ", "))
	}
	return out
}

// parseSearchParams is URLSearchParams parsing (application/x-www-form-urlencoded) followed
// by prism's searchParamsToNameValues.
func parseSearchParams(query string) *jsonv.Object {
	type pair struct{ k, v string }
	var pairs []pair
	for _, seq := range strings.Split(query, "&") {
		if seq == "" {
			continue
		}
		name, value, _ := strings.Cut(seq, "=")
		pairs = append(pairs, pair{formDecode(name), formDecode(value)})
	}
	out := jsonv.NewObject()
	for _, p := range pairs {
		if out.Has(p.k) {
			continue
		}
		var all []any
		for _, q := range pairs {
			if q.k == p.k {
				all = append(all, q.v)
			}
		}
		if len(all) == 1 {
			out.Set(p.k, all[0])
		} else {
			out.Set(p.k, all)
		}
	}
	return out
}

// formDecode is the urlencoded parser's byte decoding: + is a space, %XX are bytes, and the
// result is read as UTF-8 with replacement characters.
func formDecode(s string) string {
	s = strings.ReplaceAll(s, "+", " ")
	return percentDecodeLoose(s)
}

func percentDecodeLoose(s string) string {
	var b []byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '%' && i+2 < len(s) && isHex(s[i+1]) && isHex(s[i+2]) {
			b = append(b, unhex(s[i+1])<<4|unhex(s[i+2]))
			i += 2
			continue
		}
		b = append(b, c)
	}
	return strings.ToValidUTF8(string(b), "�")
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func unhex(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	}
	return c - 'A' + 10
}
