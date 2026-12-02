package sdk

import (
	"regexp"
	"strings"

	"mock/internal/jsonv"
)

// Description is a Description (not a PropertyBase): content and type.
type Description struct {
	content, typ any
	set          bool
}

// NewDescription is new Description(definition).
func NewDescription(def any) *Description {
	d := &Description{content: Undefined, typ: Undefined}
	if s, ok := def.(string); ok {
		def = jsonv.FromPairs(jsonv.Pair{Key: "content", Value: s}, jsonv.Pair{Key: "type", Value: "text/plain"})
	}
	if jsonv.Truthy(def) {
		d.Update(def, Undefined)
	}
	return d
}

// Update is update(content, type).
func (d *Description) Update(content, typ any) {
	if isObject(content) {
		typ = getProp(content, "type")
		content = getProp(content, "content")
	}
	d.content = content
	if !jsonv.Truthy(typ) {
		typ = "text/plain"
	}
	d.typ = typ
	d.set = true
}

// String is toString().
func (d *Description) String() string {
	if jsonv.Truthy(d.content) {
		return jsonv.ToString(d.content)
	}
	return ""
}

// ToJSON is {content, type}.
func (d *Description) ToJSON() any {
	return jsonv.FromPairs(jsonv.Pair{Key: "content", Value: d.content}, jsonv.Pair{Key: "type", Value: d.typ})
}

// initBase is PropertyBase's constructor: underscored members of the definition (or of
// its info) become the meta object "_".
func initBase(o *Obj, def any) {
	if !jsonv.Truthy(def) {
		return
	}
	if _, ok := def.(string); ok {
		return
	}
	src := def
	if info := getProp(def, "info"); jsonv.Truthy(info) {
		src = info
	}
	so, ok := src.(*jsonv.Object)
	if !ok {
		return
	}
	meta := jsonv.NewObject()
	for _, k := range so.Keys() {
		if strings.HasPrefix(k, "_") && k != "_" {
			meta.Set(strings.TrimLeft(k, "_"), so.Value(k))
		}
	}
	if meta.Len() > 0 {
		o.Set("_", meta)
	}
}

// initProperty is Property's constructor: id, name, disabled and description.
func initProperty(o *Obj, def any, requiresID bool) {
	initBase(o, def)
	src := def
	if info := getProp(def, "info"); jsonv.Truthy(def) && jsonv.Truthy(info) {
		src = info
	}
	var id any = Undefined
	switch {
	case jsonv.Truthy(src) && jsonv.Truthy(getProp(src, "id")):
		id = getProp(src, "id")
	case jsonv.Truthy(o.Get("id")):
		id = o.Get("id")
	case jsonv.Truthy(getProp(o.Get("_"), "postman_id")):
		id = getProp(o.Get("_"), "postman_id")
	case requiresID:
		id = NewID()
	}
	if jsonv.Truthy(id) {
		o.Set("id", id)
	}
	if jsonv.Truthy(src) && jsonv.Truthy(getProp(src, "name")) {
		o.Set("name", getProp(src, "name"))
	}
	if jsonv.Truthy(def) && hasProp(def, "disabled") {
		o.Set("disabled", jsonv.Truthy(getProp(def, "disabled")))
	}
	if hasProp(src, "description") {
		o.Set("description", NewDescription(getProp(src, "description")))
	}
}

// describe is Property#describe.
func describe(o *Obj, content, typ any) {
	d, ok := o.Get("description").(*Description)
	if !ok {
		d = NewDescription(Undefined)
		o.Set("description", d)
	}
	d.Update(content, typ)
}

// ---- Variable

// VariableClass is Variable.
var VariableClass = &Class{Name: "Variable", IndexKey: "key"}

func init() {
	VariableClass.New = NewVariable
	VariableClass.Update = variableUpdate
	VariableClass.ValueOf = func(o *Obj) any { return castOut(o.Get("type"), o.Get("value")) }
}

// NewVariable is new Variable(definition).
func NewVariable(def any) *Obj {
	o := newObj(VariableClass)
	initProperty(o, def, false)
	o.assign(jsonv.Pair{Key: "type", Value: "any"}, jsonv.Pair{Key: "value", Value: Undefined}, jsonv.Pair{Key: "source", Value: Undefined})
	if !jsonv.Nullish(def) {
		if hasProp(def, "key") {
			o.Set("key", getProp(def, "key"))
		}
		variableUpdate(o, def)
	}
	return o
}

var variableTypes = map[string]bool{"string": true, "boolean": true, "number": true, "array": true, "object": true, "any": true}

func castIn(typ, v any) any {
	switch jsonv.ToString(typ) {
	case "string":
		return jsonv.ToString(v)
	case "boolean":
		return jsonv.Truthy(v)
	case "number":
		return jsonv.ToNumber(v)
	case "array", "object":
		if s, ok := v.(string); ok {
			return s
		}
		if s, ok := jsonv.Stringify(v); ok {
			return s
		}
		return Undefined
	}
	return v
}

func castOut(typ, v any) any {
	switch t := jsonv.ToString(typ); t {
	case "string", "boolean", "number":
		return castIn(typ, v)
	case "array", "object":
		p, err := jsonv.Parse(jsonv.ToString(v))
		if err != nil {
			return Undefined
		}
		switch p.(type) {
		case []any:
			if t == "array" {
				return p
			}
		case *jsonv.Object:
			if t == "object" {
				return p
			}
		}
		return Undefined
	}
	return v
}

func variableSet(o *Obj, v any) { o.Set("value", castIn(o.Get("type"), v)) }

func variableUpdate(o *Obj, def any) {
	if !isObject(def) {
		return
	}
	if hasProp(def, "type") {
		t := getProp(def, "type")
		if !jsonv.Nullish(t) {
			name := strings.ToLower(jsonv.ToString(t))
			if variableTypes[name] {
				o.Set("type", name)
				if !hasProp(def, "value") {
					variableSet(o, castOut(name, o.Get("value")))
				}
			}
		}
	}
	if hasProp(def, "value") {
		variableSet(o, getProp(def, "value"))
	}
	for _, k := range []string{"system", "secret", "disabled"} {
		if hasProp(def, k) {
			o.Set(k, getProp(def, k))
		}
	}
	if hasProp(def, "description") {
		describe(o, getProp(def, "description"), Undefined)
	}
	if hasProp(def, "source") {
		o.Set("source", getProp(def, "source"))
	}
}

// NewVariableList is new VariableList(parent, populate).
func NewVariableList(parent, populate any) *List { return NewList(VariableClass, parent, populate) }

// SyncFromObject is VariableList#syncFromObject(obj, false, prune).
func (l *List) SyncFromObject(obj any, prune bool) {
	o, ok := obj.(*jsonv.Object)
	if !ok {
		return
	}
	for _, k := range o.Keys() {
		v := o.Value(k)
		if l.HasKey(k) {
			variableSet(l.One(k), v)
		} else {
			l.Add(jsonv.FromPairs(jsonv.Pair{Key: "value", Value: v}, jsonv.Pair{Key: l.indexKey, Value: k}))
		}
	}
	if prune {
		for _, k := range append([]string(nil), l.refOrder...) {
			if _, ok := l.reference[k]; ok && !o.Has(k) {
				l.RemoveKey(k)
			}
		}
	}
}

// ---- QueryParam

// QueryParamClass is QueryParam.
var QueryParamClass = &Class{Name: "QueryParam", IndexKey: "key", Multi: true}

func init() {
	QueryParamClass.New = NewQueryParam
	QueryParamClass.Update = queryParamUpdate
	QueryParamClass.ValueOf = func(o *Obj) any {
		if s, ok := o.Get("value").(string); ok {
			return s
		}
		return ""
	}
	QueryParamClass.Parse = ParseQuery
}

// NewQueryParam is new QueryParam(options).
func NewQueryParam(def any) *Obj {
	o := newObj(QueryParamClass)
	initProperty(o, def, false)
	queryParamUpdate(o, def)
	return o
}

func queryParamUpdate(o *Obj, def any) {
	if s, ok := def.(string); ok {
		p := ParseQuerySingle(s, -1, nil)
		o.assign(jsonv.Pair{Key: "key", Value: p.Value("key")}, jsonv.Pair{Key: "value", Value: p.Value("value")})
	} else {
		o.assign(jsonv.Pair{Key: "key", Value: getProp(def, "key")}, jsonv.Pair{Key: "value", Value: getProp(def, "value")})
	}
	if hasProp(def, "system") {
		o.Set("system", getProp(def, "system"))
	}
}

// ParseQuery is QueryParam.parse.
func ParseQuery(q string) []any {
	parts := strings.Split(q, "&")
	out := make([]any, len(parts))
	for i, p := range parts {
		out[i] = ParseQuerySingle(p, i, parts)
	}
	return out
}

// ParseQuerySingle is QueryParam.parseSingle(param, idx, all); idx -1 outside a map.
func ParseQuerySingle(param string, idx int, all []string) *jsonv.Object {
	if param == "" && idx >= 0 && all != nil && idx != len(all)-1 {
		return jsonv.FromPairs(jsonv.Pair{Key: "key", Value: nil}, jsonv.Pair{Key: "value", Value: nil})
	}
	i := strings.Index(param, "=")
	if i < 0 {
		return jsonv.FromPairs(jsonv.Pair{Key: "key", Value: param}, jsonv.Pair{Key: "value", Value: nil})
	}
	return jsonv.FromPairs(jsonv.Pair{Key: "key", Value: param[:i]}, jsonv.Pair{Key: "value", Value: param[i+1:]})
}

func encodeReserved(s string, equals bool) string {
	s = strings.ReplaceAll(s, "&", "%26")
	s = strings.ReplaceAll(s, "#", "%23")
	if equals {
		s = strings.ReplaceAll(s, "=", "%3D")
	}
	return s
}

func normalizeParam(s string, equals bool) string {
	if !strings.ContainsAny(s, "&#") && !(equals && strings.Contains(s, "=")) {
		return s
	}
	var b strings.Builder
	pointer := 0
	for _, m := range reExtractVars.FindAllStringIndex(s, -1) {
		b.WriteString(encodeReserved(s[pointer:m[0]], equals))
		b.WriteString(s[m[0]:m[1]])
		pointer = m[1]
	}
	if pointer < len(s) {
		b.WriteString(encodeReserved(s[pointer:], equals))
	}
	return b.String()
}

// UnparseQuerySingle is QueryParam.unparseSingle.
func UnparseQuerySingle(key, value any) string {
	out := ""
	if s, ok := key.(string); ok {
		out = normalizeParam(s, true)
	}
	if s, ok := value.(string); ok {
		out += "=" + normalizeParam(s, false)
	}
	return out
}

// UnparseQuery is QueryParam.unparse for a list of params.
func UnparseQuery(params []*Obj) string {
	var b strings.Builder
	first := true
	for _, p := range params {
		if p.Get("disabled") == true {
			continue
		}
		if !first {
			b.WriteByte('&')
		}
		first = false
		b.WriteString(UnparseQuerySingle(p.Get("key"), p.Get("value")))
	}
	return b.String()
}

// ---- Header

// HeaderClass is Header.
var HeaderClass = &Class{Name: "Header", IndexKey: "key", CaseInsensitive: true, Multi: true}

func init() {
	HeaderClass.New = func(def any) *Obj { return NewHeader(def, Undefined) }
	HeaderClass.Create = HeaderClass.New
	HeaderClass.Update = headerUpdate
	HeaderClass.ValueOf = func(o *Obj) any { return o.Get("value") }
	HeaderClass.Parse = ParseHeaders
}

func isLineTerminator(r rune) bool { return r == '\n' || r == '\r' || r == 0x2028 || r == 0x2029 }

func isJSSpace(r rune) bool { return jsTrim(string(r)) == "" }

// headerMatch is /^(\S+):(.*)$/gm.exec from pos: the key, the value, and where the match
// ends.
func headerMatch(s string, pos int) (key, value string, end int, ok bool) {
	rs := []rune(s)
	// rune index of pos
	ri := len([]rune(s[:pos]))
	for start := ri; start < len(rs); start++ {
		if start > 0 && !isLineTerminator(rs[start-1]) {
			continue
		}
		run := start
		for run < len(rs) && !isJSSpace(rs[run]) {
			run++
		}
		colon := -1
		for i := run - 1; i > start; i-- {
			if rs[i] == ':' {
				colon = i
				break
			}
		}
		if colon < 0 {
			continue
		}
		lineEnd := colon + 1
		for lineEnd < len(rs) && !isLineTerminator(rs[lineEnd]) {
			lineEnd++
		}
		return string(rs[start:colon]), string(rs[colon+1 : lineEnd]), len(string(rs[:lineEnd])), true
	}
	return "", "", 0, false
}

var headerFold = regexp.MustCompile("\r\n([ \t])")

// ParseHeaders is Header.parse(headerString).
func ParseHeaders(h string) []any {
	var out []any
	key, value, end, ok := headerMatch(h, 0)
	h = headerFold.ReplaceAllString(h, "$1")
	for ok {
		out = append(out, jsonv.FromPairs(jsonv.Pair{Key: "key", Value: key}, jsonv.Pair{Key: "value", Value: jsTrim(value)}))
		if end > len(h) {
			break
		}
		key, value, end, ok = headerMatch(h, end)
	}
	return out
}

// NewHeader is new Header(options, name).
func NewHeader(options, name any) *Obj {
	o := newObj(HeaderClass)
	initProperty(o, options, false)
	if s, ok := options.(string); ok {
		if n, isStr := name.(string); isStr {
			options = jsonv.FromPairs(jsonv.Pair{Key: "key", Value: n}, jsonv.Pair{Key: "value", Value: s})
		} else {
			options = ParseHeaderSingle(s)
		}
	}
	headerUpdate(o, options)
	return o
}

func headerUpdate(o *Obj, def any) {
	key := getProp(def, "key")
	if !jsonv.Truthy(key) {
		key = ""
	}
	o.Set("key", key)
	v := getProp(def, "value")
	if jsonv.IsUndefined(v) {
		v = ""
	}
	o.Set("value", v)
	for _, k := range []string{"system", "disabled"} {
		if hasProp(def, k) {
			o.Set(k, getProp(def, k))
		}
	}
}

// ParseHeaderSingle is Header.parseSingle.
func ParseHeaderSingle(h string) *jsonv.Object {
	i := strings.Index(h, ":")
	if i < 0 {
		i = len(h)
	}
	value := ""
	if i < len(h) {
		value = h[i+1:]
	}
	return jsonv.FromPairs(jsonv.Pair{Key: "key", Value: jsTrim(h[:i])}, jsonv.Pair{Key: "value", Value: jsTrim(value)})
}

func jsTrim(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		switch r {
		case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
			return true
		}
		return r >= 0x2000 && r <= 0x200A
	})
}

// NewHeaderList is new HeaderList(parent, headers).
func NewHeaderList(parent, headers any) *List { return NewList(HeaderClass, parent, headers) }

// ---- FormParam

// FormParamClass is FormParam.
var FormParamClass = &Class{Name: "FormParam", IndexKey: "key", Multi: true}

func init() {
	FormParamClass.New = NewFormParam
	FormParamClass.ValueOf = func(o *Obj) any { return o.Get("value") }
	FormParamClass.ToJSON = func(o *Obj) any {
		out := BaseToJSON(o)
		if out.Value("type") == "file" {
			if s, ok := out.Value("value").(string); !ok || s == "" {
				out.Delete("value")
			}
		}
		return out
	}
}

// NewFormParam is new FormParam(options).
func NewFormParam(def any) *Obj {
	o := newObj(FormParamClass)
	if jsonv.IsUndefined(def) {
		def = jsonv.NewObject()
	}
	initProperty(o, def, false)
	or := func(k string) any {
		v := getProp(def, k)
		if !jsonv.Truthy(v) {
			return ""
		}
		return v
	}
	o.Set("key", or("key"))
	o.Set("value", or("value"))
	for _, k := range []string{"type", "src", "contentType", "fileName"} {
		o.Set(k, getProp(def, k))
	}
	return o
}

// ---- RequestBody

// RequestBodyClass is RequestBody.
var RequestBodyClass = &Class{Name: "RequestBody"}

var bodyModes = map[string]string{"file": "file", "formdata": "formdata", "graphql": "graphql", "raw": "raw", "urlencoded": "urlencoded"}

func init() {
	RequestBodyClass.New = NewRequestBody
	RequestBodyClass.ToJSON = func(o *Obj) any {
		out := BaseToJSON(o)
		if f, ok := out.Value("file").(*jsonv.Object); ok && jsonv.Truthy(f.Value("content")) {
			if _, isStr := f.Value("content").(string); !isStr {
				f.Delete("content")
			}
		}
		return out
	}
}

// NewRequestBody is new RequestBody(options).
func NewRequestBody(def any) *Obj {
	o := newObj(RequestBodyClass)
	initBase(o, def)
	if !jsonv.Truthy(def) {
		return o
	}
	if s, ok := def.(string); ok {
		def = jsonv.FromPairs(jsonv.Pair{Key: "mode", Value: "raw"}, jsonv.Pair{Key: "raw", Value: s})
	}
	modeV := getProp(def, "mode")
	if !jsonv.Truthy(modeV) {
		return o
	}
	mode, ok := bodyModes[strings.ToLower(jsonv.ToString(modeV))]
	if !ok {
		mode = "raw"
	}
	urlencoded, formdata, graphql, file, raw := getProp(def, "urlencoded"), getProp(def, "formdata"), getProp(def, "graphql"), getProp(def, "file"), getProp(def, "raw")
	if jsonv.Truthy(urlencoded) {
		if s, ok := urlencoded.(string); ok {
			urlencoded = any(ParseQuery(s))
		}
		urlencoded = NewList(QueryParamClass, o, urlencoded)
	}
	if jsonv.Truthy(formdata) {
		formdata = NewList(FormParamClass, o, formdata)
	}
	if jsonv.Truthy(graphql) {
		graphql = jsonv.FromPairs(
			jsonv.Pair{Key: "query", Value: getProp(graphql, "query")},
			jsonv.Pair{Key: "operationName", Value: getProp(graphql, "operationName")},
			jsonv.Pair{Key: "variables", Value: getProp(graphql, "variables")},
		)
	}
	if s, ok := file.(string); ok {
		file = jsonv.FromPairs(jsonv.Pair{Key: "src", Value: s})
	}
	if mode == "raw" && !jsonv.Truthy(raw) {
		raw = ""
	}
	if mode == "urlencoded" && !jsonv.Truthy(urlencoded) {
		urlencoded = NewList(QueryParamClass, o, []any{})
	}
	if mode == "formdata" && !jsonv.Truthy(formdata) {
		formdata = NewList(FormParamClass, o, []any{})
	}
	if mode == "graphql" && !jsonv.Truthy(graphql) {
		graphql = jsonv.NewObject()
	}
	opts := getProp(def, "options")
	if !isObject(opts) {
		opts = Undefined
	}
	o.assign(
		jsonv.Pair{Key: "mode", Value: mode},
		jsonv.Pair{Key: "raw", Value: raw},
		jsonv.Pair{Key: "urlencoded", Value: urlencoded},
		jsonv.Pair{Key: "formdata", Value: formdata},
		jsonv.Pair{Key: "file", Value: file},
		jsonv.Pair{Key: "graphql", Value: graphql},
		jsonv.Pair{Key: "options", Value: opts},
		jsonv.Pair{Key: "disabled", Value: getProp(def, "disabled")},
	)
	return o
}

// ---- RequestAuth

// RequestAuthClass is RequestAuth.
var RequestAuthClass = &Class{Name: "RequestAuth"}

func init() { RequestAuthClass.New = func(def any) *Obj { return NewRequestAuth(def, nil) } }

// NewRequestAuth is new RequestAuth(options, parent).
func NewRequestAuth(def any, parent any) *Obj {
	o := newObj(RequestAuthClass)
	initProperty(o, def, false)
	if parent != nil {
		o.Parent = parent
	}
	if hasProp(def, "type") {
		authUse(o, getProp(def, "type"), Undefined)
	}
	if d, ok := def.(*jsonv.Object); ok {
		for _, k := range d.Keys() {
			if k != "type" {
				authUpdate(o, d.Value(k), k)
			}
		}
	}
	return o
}

func validAuthType(t any) bool {
	s, ok := t.(string)
	return ok && s != "type"
}

func authParams(o *Obj, typ string) *List {
	l, ok := o.Get(typ).(*List)
	if !ok {
		l = NewVariableList(o, Undefined)
		o.Set(typ, l)
	}
	return l
}

func authUpdate(o *Obj, options any, typ string) {
	if !isObject(options) {
		return
	}
	if typ == "" {
		typ, _ = o.Get("type").(string)
	}
	if !validAuthType(typ) {
		return
	}
	l := authParams(o, typ)
	switch x := options.(type) {
	case []any, *List:
		l.Assimilate(x)
	default:
		l.SyncFromObject(x, false)
	}
}

func authUse(o *Obj, typ, options any) {
	if !validAuthType(typ) {
		return
	}
	t := typ.(string)
	o.Set("type", t)
	l := authParams(o, t)
	switch x := options.(type) {
	case []any, *List:
		l.Assimilate(x)
	default:
		l.SyncFromObject(x, false)
	}
}
