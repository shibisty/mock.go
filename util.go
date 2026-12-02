package mock

// Ports of MSW's URL, cookie, MIME type and multipart utilities. Each function names its
// MSW original. location is the document location MSW sees in a browser-like environment
// (jsdom); mock runs as Node.js does, where there is none, and passes "".

import (
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"mock/internal/js"
	"mock/internal/urlpattern"
	"mock/internal/whatwg"
)

// getCleanUrlString removes the query and the fragment from a URL or a path pattern,
// keeping optional parameters such as ":id?" (utils/get-clean-url-string.ts).
//
// The original is one regular expression with a lookahead:
//
//	/(:[a-zA-Z_]\w*\?(?=[/#]|\.:[a-zA-Z_]|$))|[?#].*$/g  →  "$1"
func getCleanUrlString(url string) string {
	s := js.S(url)
	var out js.String
	i := 0
	for i < len(s) {
		c := s[i]
		if c == ':' && i+1 < len(s) && isIdentStart(s[i+1]) {
			j := i + 2
			for j < len(s) && isWordChar(s[j]) {
				j++
			}
			// ":name?" followed by "/", "#", ".:" + identifier start, or the end.
			if j < len(s) && s[j] == '?' {
				k := j + 1
				if k == len(s) || s[k] == '/' || s[k] == '#' ||
					(k+2 < len(s) && s[k] == '.' && s[k+1] == ':' && isIdentStart(s[k+2])) {
					out = append(out, s[i:k]...)
					i = k
					continue
				}
			}
			// The parameter itself is ordinary text; a "?" after it starts the query.
			out = append(out, s[i:j]...)
			i = j
			continue
		}
		if c == '?' || c == '#' {
			// "[?#].*$": "." does not match line terminators, so the match must reach the
			// end of the input without one; otherwise this "?" or "#" is kept.
			if !containsLineTerminator(s[i:]) {
				break
			}
		}
		out = append(out, c)
		i++
	}
	return out.String()
}

func isIdentStart(c uint16) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

func isWordChar(c uint16) bool { return isIdentStart(c) || (c >= '0' && c <= '9') }

func containsLineTerminator(s js.String) bool {
	for _, c := range s {
		if c == '\n' || c == '\r' || c == 0x2028 || c == 0x2029 {
			return true
		}
	}
	return false
}

var absoluteURLRe = regexp.MustCompile(`(?i)^([a-z][a-z\d+\-.]*:)?//`)

// isAbsoluteUrl (core/utils/url/is-absolute-url.ts).
func isAbsoluteUrl(url string) bool { return absoluteURLRe.MatchString(url) }

// getAbsoluteUrl resolves a relative path against baseUrl or the document location
// (core/utils/url/get-absolute-url.ts). Errors are the exceptions of the original.
func getAbsoluteUrl(path, baseURL, location string) (string, error) {
	if isAbsoluteUrl(path) || strings.HasPrefix(path, "*") {
		return path, nil
	}
	origin := baseURL
	if origin == "" {
		origin = location
	}
	if origin == "" {
		return path, nil
	}
	encoded, err := js.EncodeURI(js.S(path))
	if err != nil {
		return "", err
	}
	u, err := whatwg.ParseString(encoded.String(), origin)
	if err != nil {
		return "", errors.New("TypeError: Invalid URL")
	}
	decoded, err := js.DecodeURI(js.S(u.Href()))
	if err != nil {
		return "", err
	}
	return decoded.String(), nil
}

// normalizePath (core/utils/matching/normalize-path.ts) for string paths.
func normalizePath(path, baseURL, location string) (string, error) {
	abs, err := getAbsoluteUrl(path, baseURL, location)
	if err != nil {
		return "", err
	}
	return getCleanUrlString(abs), nil
}

// getCleanUrl is @mswjs/interceptors' getCleanUrl(url): origin and pathname.
func getCleanUrl(u *whatwg.URL) string { return u.Origin() + u.Pathname() }

// Params are the parameters a request handler captured from the request URL. A name that
// occurs more than once in the path pattern has several values. RegExp paths capture
// their groups as "0", "1", ...
type Params map[string][]string

// Get returns the first value of name, or "".
func (p Params) Get(name string) string {
	if v := p[name]; len(v) > 0 {
		return v[0]
	}
	return ""
}

func fromPatternParams(p urlpattern.Params) Params {
	out := Params{}
	for k, v := range p {
		switch x := v.(type) {
		case string:
			out[k] = []string{x}
		case []string:
			out[k] = x
		}
	}
	return out
}

// match is MSW's Match.
type match struct {
	Matches bool
	Params  Params
}

// matchRequestUrl matches a request URL against a path pattern
// (core/utils/matching/match-request-url.ts).
func matchRequestUrl(u *whatwg.URL, pattern string, baseURL, location string) (match, error) {
	clean := getCleanUrl(u)
	normalized, err := normalizePath(pattern, baseURL, location)
	if err != nil {
		return match{}, err
	}
	r, err := urlpattern.Match(normalized, clean)
	if err != nil {
		return match{}, err
	}
	return match{Matches: r.Matches, Params: fromPatternParams(r.Params)}, nil
}

// matchRequestUrlRegexp is matchRequestUrl for a RegExp pattern: the groups become
// parameters "0", "1", ...; a group that did not take part in the match is left out (it
// is undefined in MSW).
func matchRequestUrlRegexp(u *whatwg.URL, re *regexp.Regexp) match {
	clean := getCleanUrl(u)
	sub := re.FindStringSubmatchIndex(clean)
	params := Params{}
	for i := 2; i < len(sub); i += 2 {
		if sub[i] >= 0 {
			params[strconv.Itoa(i/2-1)] = []string{clean[sub[i]:sub[i+1]]}
		}
	}
	return match{Matches: sub != nil, Params: params}
}

// toPublicUrl (core/utils/request/to-public-url.ts).
func toPublicUrl(u *whatwg.URL, location string) string {
	if location != "" {
		if loc, err := whatwg.Parse(location, nil); err == nil && loc.Origin() == u.Origin() {
			return u.Pathname()
		}
	}
	return u.Origin() + u.Pathname()
}

// isStringEqual is a case-insensitive comparison (core/utils/internal/is-string-equal.ts).
func isStringEqual(actual, expected string) bool { return js.ToLower(actual) == js.ToLower(expected) }

// getAllAcceptedMimeTypes returns the types of an Accept header by precedence
// (core/utils/request/get-all-accepted-mime-types.ts).
func getAllAcceptedMimeTypes(accept *string) []string {
	if accept == nil {
		return []string{}
	}
	type entry struct {
		typ            string
		quality        float64
		specificity    int
		parameterCount int
	}
	var accepted []entry
	for _, part := range strings.Split(*accept, ",") {
		fields := strings.Split(part, ";")
		for i := range fields {
			fields[i] = jsTrim(fields[i])
		}
		typ, params := fields[0], fields[1:]
		quality, count := 1.0, 0
		for _, param := range params {
			kv := strings.Split(param, "=")
			key := jsTrim(kv[0])
			if key == "q" {
				value := "undefined"
				if len(kv) > 1 {
					value = jsTrim(kv[1])
				}
				quality = jsNumber(value)
			} else {
				count++
			}
		}
		if quality == 0 {
			continue
		}
		media := strings.Split(typ, "/")
		specificity := 2
		if media[0] == "*" {
			specificity = 0
		} else if len(media) > 1 && media[1] == "*" {
			specificity = 1
		}
		accepted = append(accepted, entry{typ, quality, specificity, count})
	}
	// Array.prototype.sort is stable; the comparator's NaN results count as 0.
	sort.SliceStable(accepted, func(i, j int) bool {
		l, r := accepted[i], accepted[j]
		if r.quality != l.quality {
			return r.quality-l.quality < 0
		}
		if r.specificity != l.specificity {
			return r.specificity < l.specificity
		}
		return r.parameterCount < l.parameterCount
	})
	out := make([]string, len(accepted))
	for i, e := range accepted {
		out[i] = e.typ
	}
	return out
}

// jsTrim is String.prototype.trim() for the whitespace that appears in headers.
func jsTrim(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		switch r {
		case ' ', '\t', '\n', '\v', '\f', '\r', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
			return true
		}
		return r >= 0x2000 && r <= 0x200A
	})
}

// jsNumber is Number(string) for the values an Accept header carries.
func jsNumber(s string) float64 {
	s = jsTrim(s)
	if s == "" {
		return 0
	}
	if s == "Infinity" || s == "+Infinity" {
		return posInf
	}
	if s == "-Infinity" {
		return negInf
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "0x") || strings.HasPrefix(lower, "0o") || strings.HasPrefix(lower, "0b") {
		base := map[byte]int{'x': 16, 'o': 8, 'b': 2}[lower[1]]
		if n, err := strconv.ParseUint(s[2:], base, 64); err == nil {
			return float64(n)
		}
		return nan
	}
	for _, c := range s {
		if !strings.ContainsRune("0123456789.eE+-", c) {
			return nan
		}
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nan
	}
	return f
}

// parseCookies is the cookie package's parseCookie() with MSW's filtering
// (core/utils/request/get-request-cookies.ts). Names keep their first value.
func parseCookies(str string) map[string]string {
	obj := map[string]string{}
	s := js.S(str)
	n := len(s)
	if n < 2 {
		return obj
	}
	index := 0
	for {
		eq := s.IndexOfUnit('=', index)
		if eq == -1 {
			eq = n
		}
		if eq == n {
			break
		}
		end := s.IndexOfUnit(';', index)
		if end == -1 {
			end = n
		}
		if eq > end {
			index = s.LastIndexOfUnit(';', eq-1) + 1
			if index >= n {
				break
			}
			continue
		}
		key := valueSlice(s, index, eq).String()
		if _, ok := obj[key]; !ok {
			v := valueSlice(s, eq+1, end)
			if v.IndexOfUnit('%', 0) != -1 {
				if d, err := js.DecodeURIComponent(v); err == nil {
					v = d
				}
			}
			obj[key] = v.String()
		}
		index = end + 1
		if index >= n {
			break
		}
	}
	return obj
}

func valueSlice(s js.String, lo, hi int) js.String {
	if lo == hi {
		return js.String{}
	}
	for lo < hi && (s[lo] == ' ' || s[lo] == '\t') {
		lo++
	}
	for hi > lo && (s[hi-1] == ' ' || s[hi-1] == '\t') {
		hi--
	}
	return s.Slice(lo, hi)
}

// MultipartFile is a file field of a multipart/form-data body.
type MultipartFile struct {
	Name        string
	ContentType string
	Body        string
}

// multipartHeaders parses part headers like headers-polyfill's stringToHeaders.
func multipartHeaders(str string) map[string]string {
	h := map[string]string{}
	for _, line := range regexp.MustCompile(`[\r\n]+`).Split(jsTrim(str), -1) {
		if jsTrim(line) == "" {
			continue
		}
		parts := strings.Split(line, ": ")
		name, value := parts[0], strings.Join(parts[1:], ": ")
		if !validHeaderName(name) || jsTrim(value) != value || strings.ContainsAny(value, "\x00\n\r") {
			continue // headers-polyfill ignores invalid headers
		}
		name = strings.ToLower(name)
		if prev, ok := h[name]; ok {
			value = prev + ", " + value
		}
		h[name] = value
	}
	return h
}

func validHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c > 127 || c <= 32 || strings.IndexByte("()<>@,;:\\\"/[]?={}\x7f", c) >= 0 {
			return false
		}
	}
	return true
}

// parseMultipartData parses a multipart/form-data body; nil when it cannot
// (core/utils/internal/parse-multipart-data.ts). Values are strings or *MultipartFile, a
// name used more than once collects them in order.
func parseMultipartData(data string, contentType string) map[string][]any {
	if contentType == "" {
		return nil
	}
	directives := regexp.MustCompile(`; *`).Split(contentType, -1)[1:]
	boundary := ""
	for _, d := range directives {
		if strings.HasPrefix(d, "boundary=") {
			boundary = strings.TrimPrefix(d, "boundary=")
			break
		}
	}
	if boundary == "" {
		return nil
	}
	re := regexp.MustCompile("--+" + regexp.QuoteMeta(boundary))
	var fields []string
	for _, chunk := range re.Split(data, -1) {
		if strings.HasPrefix(chunk, "\r\n") && strings.HasSuffix(chunk, "\r\n") {
			fields = append(fields, strings.TrimSuffix(jsTrimStart(chunk), "\r\n"))
		}
	}
	if len(fields) == 0 {
		return nil
	}
	body := map[string][]any{}
	for _, field := range fields {
		parts := strings.Split(field, "\r\n\r\n")
		headers := multipartHeaders(parts[0])
		content := strings.Join(parts[1:], "\r\n\r\n")
		disposition := headers["content-disposition"]
		if disposition == "" {
			return nil // '"Content-Disposition" header is required.'
		}
		directives := map[string]*string{}
		for _, chunk := range strings.Split(disposition, ";") {
			kv := strings.Split(jsTrim(chunk), "=")
			v := strings.Join(kv[1:], "=")
			directives[kv[0]] = &v
		}
		name := ""
		if v := directives["name"]; v != nil {
			name = jsSliceInner(*v)
		} else {
			name = "undefined"
		}
		var value any = content
		if f := directives["filename"]; f != nil {
			ct := headers["content-type"]
			if ct == "" {
				ct = "text/plain"
			}
			value = &MultipartFile{Name: jsSliceInner(*f), ContentType: blobType(ct), Body: content}
		}
		body[name] = append(body[name], value)
	}
	return body
}

// blobType is the type a File gets from its options: lower-cased, or "" when it has
// characters outside U+0020–U+007E.
func blobType(t string) string {
	for i := 0; i < len(t); i++ {
		if t[i] < 0x20 || t[i] > 0x7e {
			return ""
		}
	}
	return strings.ToLower(t)
}

// jsSliceInner is value.slice(1, -1).
func jsSliceInner(v string) string {
	s := js.S(v)
	if len(s) < 2 {
		return ""
	}
	return s.Slice(1, len(s)-1).String()
}

func jsTrimStart(s string) string {
	t := jsTrim(s + "x")
	return t[:len(t)-1]
}

var (
	commonAssetHostRe = regexp.MustCompile(`(fonts\.googleapis\.com)`)
	commonAssetExtRe  = regexp.MustCompile(`(?i)\.(s?css|less|m?jsx?|m?tsx?|html|ttf|otf|woff|woff2|eot|gif|jpe?g|png|avif|webp|ico|svg|mp4|webm|ogg|mov|mp3|wav|ogg|flac|aac|pdf|txt|csv|json|xml|md|zip|tar|gz|rar|7z)$`)
)

// isCommonAssetRequest reports whether a request is for a static asset, which unhandled
// request warnings skip (utils/is-common-asset-request.ts).
func isCommonAssetRequest(u *whatwg.URL) bool {
	if u.Protocol() == "file:" || commonAssetHostRe.MatchString(u.Hostname()) {
		return true
	}
	p := u.Pathname()
	if strings.Contains(p, "node_modules") || strings.Contains(p, "@vite") {
		return true
	}
	return commonAssetExtRe.MatchString(p)
}

// jsonParse is JSON.parse that returns ok=false instead of throwing
// (core/utils/internal/json-parse.ts).
func jsonParse(s string) (any, bool) {
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		return nil, false
	}
	return v, true
}

var (
	posInf = math.Inf(1)
	negInf = math.Inf(-1)
	nan    = math.NaN()
)
