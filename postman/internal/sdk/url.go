package sdk

import (
	"regexp"
	"sort"
	"strings"

	"mock/internal/jsonv"
)

var reExtractVars = regexp.MustCompile(`\{\{([^{}]*?)\}\}`)
var reAllVariables = regexp.MustCompile(`\{\{[^{}]*\}\}`)

// replacementTracker is postman-url-encoder's ReplacementTracker: where "{{var}}" was
// replaced by "_" before parsing, to put it back after.
type replacementTracker struct {
	values  []string
	indexes []int
	offset  int
}

func (t *replacementTracker) add(value string, index int) {
	t.values = append(t.values, value)
	t.indexes = append(t.indexes, index-t.offset)
	t.offset += len(value) - 1
}

func (t *replacementTracker) lowerIndex(index int) int {
	i := sort.Search(len(t.indexes), func(i int) bool { return t.indexes[i] >= index })
	if i >= len(t.indexes) {
		return -1
	}
	return i
}

func (t *replacementTracker) applyString(input string, begin, end int) string {
	if input == "" {
		return input
	}
	i := t.lowerIndex(begin)
	if i == -1 {
		return input
	}
	offset := 0
	for ; i < len(t.indexes); i++ {
		ri := t.indexes[i]
		if ri >= end {
			break
		}
		ri = offset + ri - begin
		input = input[:ri] + t.values[i] + input[ri+1:]
		offset += len(t.values[i]) - 1
	}
	return input
}

func (t *replacementTracker) applyList(input []string, begin int) []string {
	for i, v := range input {
		end := begin + len(v)
		input[i] = t.applyString(v, begin, end)
		begin += len(v) + 1
	}
	return input
}

type urlPart struct {
	str        *string
	list       []string
	begin, end int
}

func jsTrimLeft(s string) string {
	return strings.TrimLeftFunc(s, func(r rune) bool { return jsTrim(string(r)) == "" })
}

// ParseURL is postman-url-encoder's parser: protocol, auth, host, port, path, query and
// hash of a URL that may hold {{variables}}.
func ParseURL(raw string) *jsonv.Object {
	out := jsonv.FromPairs(
		jsonv.Pair{Key: "raw", Value: raw},
		jsonv.Pair{Key: "protocol", Value: Undefined},
		jsonv.Pair{Key: "auth", Value: Undefined},
		jsonv.Pair{Key: "host", Value: Undefined},
		jsonv.Pair{Key: "port", Value: Undefined},
		jsonv.Pair{Key: "path", Value: Undefined},
		jsonv.Pair{Key: "query", Value: Undefined},
		jsonv.Pair{Key: "hash", Value: Undefined},
	)
	if raw == "" {
		return out
	}
	raw = jsTrimLeft(raw)
	out.Set("raw", raw)
	var rt replacementTracker
	s := raw
	if locs := reAllVariables.FindAllStringIndex(raw, -1); len(locs) > 0 {
		var b strings.Builder
		pointer := 0
		for _, m := range locs {
			b.WriteString(raw[pointer:m[0]])
			b.WriteByte('_')
			rt.add(raw[m[0]:m[1]], m[0])
			pointer = m[1]
		}
		b.WriteString(raw[pointer:])
		s = b.String()
	}
	var protocol, auth, host, port, path, query, hash urlPart
	pointer, length := 0, len(s)
	str := func(v string) *string { return &v }
	if i := strings.IndexByte(s, '#'); i != -1 {
		hash = urlPart{str: str(s[i+1:]), begin: pointer + i + 1, end: pointer + length}
		s = s[:i]
		length = i
	}
	if i := strings.IndexByte(s, '?'); i != -1 {
		query = urlPart{list: strings.Split(s[i+1:], "&"), begin: pointer + i + 1, end: pointer + length}
		s = s[:i]
		length = i
	}
	s = strings.ReplaceAll(s, `\`, "/")
	if i := strings.Index(s, "://"); i != -1 {
		protocol = urlPart{str: str(s[:i]), begin: pointer, end: pointer + i}
		s = s[i+3:]
		length -= i + 3
		pointer += i + 3
		withSlashes := length
		trimmed := strings.TrimLeft(s, "/")
		if strings.ToLower(*protocol.str) == "file" && len(trimmed) != len(s) {
			trimmed = "/" + trimmed
		}
		s = trimmed
		length = len(s)
		pointer += withSlashes - length
	}
	if i := strings.IndexByte(s, '/'); i != -1 {
		path = urlPart{list: strings.Split(s[i+1:], "/"), begin: pointer + i + 1, end: pointer + length}
		s = s[:i]
		length = i
	}
	var authList []string
	if i := strings.LastIndexByte(s, '@'); i != -1 {
		a := s[:i]
		auth = urlPart{begin: pointer, end: pointer + i}
		s = s[i+1:]
		length -= i + 1
		pointer += i + 1
		if j := strings.IndexByte(a, ':'); j != -1 {
			authList = []string{a[:j], a[j+1:]}
		} else {
			authList = []string{a}
		}
		auth.list = authList
	}
	if i := strings.LastIndexByte(s, ':'); i != -1 && !strings.Contains(s[i+1:], "]") {
		port = urlPart{str: str(s[i+1:]), begin: pointer + i + 1, end: pointer + length}
		s = s[:i]
		length = i
	}
	if s != "" {
		host = urlPart{list: strings.Split(s, "."), begin: pointer, end: pointer + length}
	}
	if len(rt.values) > 0 {
		for _, p := range []*urlPart{&protocol, &auth, &host, &port, &path, &query, &hash} {
			if p.str != nil && *p.str != "" {
				v := rt.applyString(*p.str, p.begin, p.end)
				p.str = &v
			} else if p.list != nil {
				p.list = rt.applyList(p.list, p.begin)
			}
		}
	}
	strVal := func(p urlPart) any {
		if p.str == nil {
			return Undefined
		}
		return *p.str
	}
	listVal := func(p urlPart) any {
		if p.list == nil {
			return Undefined
		}
		l := make([]any, len(p.list))
		for i, v := range p.list {
			l[i] = v
		}
		return l
	}
	out.Set("protocol", strVal(protocol))
	out.Set("auth", listVal(auth))
	out.Set("host", listVal(host))
	out.Set("port", strVal(port))
	out.Set("path", listVal(path))
	out.Set("query", listVal(query))
	out.Set("hash", strVal(hash))
	return out
}

// parsePathVariable is the name of a ":name" path segment, or "".
func parsePathVariable(seg string) string {
	if !strings.HasPrefix(seg, ":") {
		return ""
	}
	if i := strings.IndexByte(seg, '.'); i != -1 {
		return seg[1:i]
	}
	return seg[1:]
}

// URLParse is Url.parse.
func URLParse(raw string) *jsonv.Object {
	u := ParseURL(raw)
	if a, ok := u.Value("auth").([]any); ok {
		pw := any(Undefined)
		if len(a) > 1 {
			pw = a[1]
		}
		u.Set("auth", jsonv.FromPairs(jsonv.Pair{Key: "user", Value: a[0]}, jsonv.Pair{Key: "password", Value: pw}))
	}
	if q, ok := u.Value("query").([]any); ok {
		all := make([]string, len(q))
		for i, e := range q {
			all[i] = e.(string)
		}
		out := make([]any, len(q))
		for i, e := range all {
			out[i] = ParseQuerySingle(e, i, all)
		}
		u.Set("query", out)
	}
	var vars []any
	seen := map[string]bool{}
	if p, ok := u.Value("path").([]any); ok {
		for _, seg := range p {
			if name := parsePathVariable(jsonv.ToString(seg)); name != "" && !seen[name] {
				seen[name] = true
				vars = append(vars, jsonv.FromPairs(jsonv.Pair{Key: "key", Value: name}))
			}
		}
	}
	if len(vars) > 0 {
		u.Set("variable", vars)
	} else {
		u.Set("variable", Undefined)
	}
	return u
}

// splitDomain splits a host on the dots that are not inside a "{{variable}}".
func splitDomain(h string) []any {
	var out []any
	start := 0
	for i := 0; i < len(h); i++ {
		if h[i] != '.' {
			continue
		}
		rest := h[i+1:]
		if j := strings.IndexByte(rest, '{'); j >= 0 {
			rest = rest[:j]
		}
		if strings.Contains(rest, "}}") {
			continue
		}
		out = append(out, h[start:i])
		start = i + 1
	}
	return append(out, h[start:])
}

// URLClass is Url.
var URLClass = &Class{Name: "Url"}

func init() { URLClass.New = NewURL }

// NewURL is new Url(options).
func NewURL(def any) *Obj {
	o := newObj(URLClass)
	initBase(o, def)
	URLUpdate(o, def)
	return o
}

// URLUpdate is Url#update(url).
func URLUpdate(o *Obj, url any) {
	if !jsonv.Truthy(url) {
		url = ""
	}
	parsed := url
	if s, ok := url.(string); ok {
		parsed = URLParse(s)
	}
	auth, protocol, port, path, hash, host, query, variable := getProp(parsed, "auth"), getProp(parsed, "protocol"),
		getProp(parsed, "port"), getProp(parsed, "path"), getProp(parsed, "hash"), getProp(parsed, "host"),
		getProp(parsed, "query"), getProp(parsed, "variable")
	if jsonv.Truthy(query) {
		if s, ok := query.(string); ok {
			query = any(ParseQuery(s))
		}
		if qo, ok := query.(*jsonv.Object); ok && qo.Len() > 0 {
			var list []any
			for _, k := range qo.Keys() {
				list = append(list, jsonv.FromPairs(jsonv.Pair{Key: "key", Value: k}, jsonv.Pair{Key: "value", Value: qo.Value(k)}))
			}
			query = list
		}
	}
	if vs, ok := variable.([]any); ok {
		for _, v := range vs {
			if vo, ok := v.(*jsonv.Object); ok {
				k := vo.Value("key")
				if !jsonv.Truthy(k) {
					k = vo.Value("id")
				}
				vo.Set("key", k)
			}
		}
	}
	if p, ok := path.(string); ok {
		if len(p) > 1 && strings.HasPrefix(p, "/") {
			p = p[1:]
		}
		switch p {
		case "":
			path = Undefined
		case "/":
			path = []any{""}
		default:
			var segs []any
			for _, seg := range strings.Split(p, "/") {
				segs = append(segs, seg)
			}
			path = segs
		}
	}
	if h, ok := host.(string); ok {
		host = splitDomain(h)
	}
	if !jsonv.Truthy(query) {
		query = []any{}
	}
	if !jsonv.Truthy(variable) {
		variable = []any{}
	}
	o.assign(
		jsonv.Pair{Key: "auth", Value: auth},
		jsonv.Pair{Key: "protocol", Value: protocol},
		jsonv.Pair{Key: "port", Value: port},
		jsonv.Pair{Key: "path", Value: path},
		jsonv.Pair{Key: "hash", Value: hash},
		jsonv.Pair{Key: "host", Value: host},
		jsonv.Pair{Key: "query", Value: NewList(QueryParamClass, o, query)},
		jsonv.Pair{Key: "variables", Value: NewVariableList(o, variable)},
	)
}

// URLAddQueryParams is Url#addQueryParams(params).
func URLAddQueryParams(o *Obj, params any) {
	if s, ok := params.(string); ok {
		params = any(ParseQuery(s))
	}
	o.Get("query").(*List).Populate(params)
}

// URLString is Url#toString().
func URLString(o *Obj) string {
	var b strings.Builder
	if p, ok := o.Get("protocol").(string); ok && p != "" {
		b.WriteString(p)
		if !strings.HasSuffix(p, "://") {
			b.WriteString("://")
		}
	}
	if auth := o.Get("auth"); jsonv.Truthy(auth) {
		var as *string
		if u, ok := getProp(auth, "user").(string); ok {
			as = &u
		}
		if pw, ok := getProp(auth, "password").(string); ok {
			s := ""
			if as != nil {
				s = *as
			}
			s += ":" + pw
			as = &s
		}
		if as != nil {
			b.WriteString(*as + "@")
		}
	}
	if jsonv.Truthy(o.Get("host")) {
		b.WriteString(URLHost(o))
	}
	if port := o.Get("port"); !jsonv.Nullish(port) {
		b.WriteString(":" + jsonv.ToString(port))
	}
	if jsonv.Truthy(o.Get("path")) {
		b.WriteString(URLPath(o))
	}
	if q, ok := o.Get("query").(*List); ok && q.Count() > 0 {
		qs := UnparseQuery(q.Members)
		ok := true
		if qs == "" {
			ok = false
			for _, m := range q.Members {
				if m.Get("disabled") != true && jsonv.Truthy(m.Get("disabled")) == false {
					ok = true
					break
				}
			}
		}
		if ok {
			b.WriteString("?" + qs)
		}
	}
	if h, ok := o.Get("hash").(string); ok {
		b.WriteString("#" + h)
	}
	return b.String()
}

// URLHost is Url#getHost().
func URLHost(o *Obj) string {
	switch h := o.Get("host").(type) {
	case []any:
		parts := make([]string, len(h))
		for i, p := range h {
			parts[i] = arrayElemString(p)
		}
		return strings.Join(parts, ".")
	case jsonv.Undefined, nil:
		return ""
	default:
		return jsonv.ToString(h)
	}
}

func arrayElemString(v any) string {
	if jsonv.Nullish(v) {
		return ""
	}
	return jsonv.ToString(v)
}

// URLPath is Url#getPath() with path variables resolved.
func URLPath(o *Obj) string {
	p, _ := o.Get("path").([]any)
	vars, _ := o.Get("variables").(*List)
	segs := make([]string, len(p))
	for i, s := range p {
		seg := arrayElemString(s)
		if key := parsePathVariable(seg); key != "" && vars != nil {
			if v := vars.One(key); v != nil {
				if val, ok := VariableClass.ValueOf(v).(string); ok && val != "" {
					seg = val + seg[len(key)+1:]
				}
			}
		}
		segs[i] = seg
	}
	return "/" + strings.Join(segs, "/")
}
