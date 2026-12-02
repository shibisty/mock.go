package sdk

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"mock/internal/jsonv"
)

// ---- Request

// RequestClass is Request.
var RequestClass = &Class{Name: "Request"}

func init() {
	RequestClass.New = NewRequest
	RequestClass.ToJSON = func(o *Obj) any {
		out := BaseToJSON(o)
		if h, ok := out.Value("header").([]any); ok && len(h) == 0 {
			out.Delete("header")
		}
		return out
	}
}

func methodOf(v any) string {
	if jsonv.Nullish(v) {
		return "GET"
	}
	return strings.ToUpper(jsonv.ToString(v))
}

// NewRequest is new Request(options).
func NewRequest(def any) *Obj {
	o := newObj(RequestClass)
	initProperty(o, def, false)
	if s, ok := def.(string); ok {
		def = jsonv.FromPairs(jsonv.Pair{Key: "url", Value: s})
	}
	method := "GET"
	if hasProp(def, "method") {
		method = methodOf(getProp(def, "method"))
	}
	var header any = Undefined
	if jsonv.Truthy(def) {
		header = getProp(def, "header")
	}
	o.assign(
		jsonv.Pair{Key: "url", Value: NewURL(Undefined)},
		jsonv.Pair{Key: "headers", Value: NewHeaderList(o, header)},
		jsonv.Pair{Key: "method", Value: method},
	)
	RequestUpdate(o, def)
	return o
}

// RequestUpdate is Request#update(options).
func RequestUpdate(o *Obj, def any) {
	if !jsonv.Truthy(def) {
		return
	}
	if hasProp(def, "url") {
		URLUpdate(o.Get("url").(*Obj), getProp(def, "url"))
	}
	if h := getProp(def, "header"); jsonv.Truthy(h) {
		o.Get("headers").(*List).Repopulate(h)
	}
	if hasProp(def, "method") {
		o.Set("method", methodOf(getProp(def, "method")))
	}
	var body any = Undefined
	if hasProp(def, "body") {
		body = NewRequestBody(getProp(def, "body"))
	}
	var auth any = Undefined
	if a := getProp(def, "auth"); jsonv.Truthy(a) {
		auth = NewRequestAuth(a, nil)
	}
	and := func(k string) any {
		v := getProp(def, k)
		if !jsonv.Truthy(v) {
			return v
		}
		return CloneElement(v)
	}
	o.mergeDefined(
		jsonv.Pair{Key: "body", Value: body},
		jsonv.Pair{Key: "auth", Value: auth},
		jsonv.Pair{Key: "proxy", Value: and("proxy")},
		jsonv.Pair{Key: "certificate", Value: and("certificate")},
	)
}

// RequestAddHeader is Request#addHeader(header).
func RequestAddHeader(o *Obj, h any) { o.Get("headers").(*List).Add(h) }

// ---- Cookie

// CookieClass is Cookie.
var CookieClass = &Class{Name: "Cookie", IndexKey: "name", CaseInsensitive: true, Multi: true}

func init() { CookieClass.New = NewCookie }

var cookieAttributes = map[string]string{"httponly": "httpOnly", "secure": "secure", "domain": "domain", "path": "path", "max-age": "maxAge", "session": "session", "expires": "expires"}

func choose(vals ...any) any {
	for _, v := range vals {
		switch x := v.(type) {
		case string:
			if x != "" {
				return x
			}
		case []any:
			if len(x) > 0 {
				return x
			}
		case *jsonv.Object:
			if x.Len() > 0 {
				return x
			}
		}
	}
	return Undefined
}

// NewCookie is new Cookie(options).
func NewCookie(def any) *Obj {
	o := newObj(CookieClass)
	initBase(o, def)
	if s, ok := def.(string); ok {
		def = parseCookie(s)
	}
	if !jsonv.Truthy(def) {
		return o
	}
	var expires any = getProp(def, "expires")
	if s, ok := expires.(string); ok {
		expires = jsDate(s)
	}
	b := func(k string) any {
		if !hasProp(def, k) {
			return Undefined
		}
		return jsonv.Truthy(getProp(def, k))
	}
	var maxAge any = Undefined
	if hasProp(def, "maxAge") {
		maxAge = jsonv.ToNumber(getProp(def, "maxAge"))
	}
	var value any = Undefined
	if v := getProp(def, "value"); jsonv.Truthy(v) {
		value = ensureEncoded(jsonv.ToString(v))
	}
	ext := getProp(def, "extensions")
	if !jsonv.Truthy(ext) {
		ext = Undefined
	}
	o.mergeDefined(
		jsonv.Pair{Key: "name", Value: choose(getProp(def, "name"), getProp(def, "key"))},
		jsonv.Pair{Key: "expires", Value: expires},
		jsonv.Pair{Key: "maxAge", Value: maxAge},
		jsonv.Pair{Key: "domain", Value: getProp(def, "domain")},
		jsonv.Pair{Key: "path", Value: getProp(def, "path")},
		jsonv.Pair{Key: "secure", Value: b("secure")},
		jsonv.Pair{Key: "httpOnly", Value: b("httpOnly")},
		jsonv.Pair{Key: "hostOnly", Value: b("hostOnly")},
		jsonv.Pair{Key: "session", Value: b("session")},
		jsonv.Pair{Key: "value", Value: value},
		jsonv.Pair{Key: "extensions", Value: ext},
	)
	return o
}

// jsDate is new Date(s) as JSON: its ISO string, or null when invalid.
func jsDate(s string) any {
	for _, layout := range []string{time.RFC1123, time.RFC1123Z, time.RFC3339Nano, "Mon, 02-Jan-2006 15:04:05 MST", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC().Format("2006-01-02T15:04:05.000Z")
		}
	}
	return nil
}

func ensureEncoded(s string) string {
	if d, err := url.PathUnescape(s); err == nil {
		s = d
	}
	return encodeURIComponent(s)
}

func encodeURIComponent(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-_.!~*'()", c) >= 0 {
			b.WriteByte(c)
		} else {
			b.WriteString("%" + strings.ToUpper(strconv.FormatInt(int64(c)|0x100, 16)[1:]))
		}
	}
	return b.String()
}

var cookiePairSplit = regexp.MustCompile(`;\s*`)

func parseCookie(s string) *jsonv.Object {
	pairs := cookiePairSplit.Split(s, -1)
	split := func(p string) (string, any) {
		parts := strings.Split(p, "=")
		key := strings.TrimSpace(parts[0])
		var value any = true
		if len(parts) > 1 {
			v := strings.TrimSpace(parts[1])
			if strings.HasPrefix(v, `"`) {
				v = v[1 : len(v)-1+boolInt(len(v) < 2)]
			}
			value = v
		}
		return key, value
	}
	obj := jsonv.NewObject()
	k, v := split(pairs[0])
	obj.Set("key", k)
	obj.Set("value", v)
	for _, p := range pairs[1:] {
		k, v := split(p)
		if a, ok := cookieAttributes[strings.ToLower(k)]; ok {
			obj.Set(a, v)
		} else {
			ext, _ := obj.Value("extensions").([]any)
			obj.Set("extensions", append(ext, jsonv.FromPairs(jsonv.Pair{Key: "key", Value: k}, jsonv.Pair{Key: "value", Value: v})))
		}
	}
	if !jsonv.Truthy(obj.Value("domain")) {
		obj.Set("hostOnly", true)
	}
	return obj
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ---- Response

// ResponseClass is Response.
var ResponseClass = &Class{Name: "Response"}

func init() {
	ResponseClass.New = NewResponse
	ResponseClass.ToJSON = func(o *Obj) any {
		out := BaseToJSON(o)
		out.Delete("_details")
		return out
	}
}

// NewResponse is new Response(options).
func NewResponse(def any) *Obj {
	o := newObj(ResponseClass)
	initProperty(o, def, true)
	if jsonv.Nullish(def) {
		def = jsonv.NewObject()
	}
	code := getProp(def, "code")
	reason, hasReason := httpReasons[jsonv.ToString(code)]
	details := jsonv.NewObject()
	if hasReason {
		details.Set("name", reason)
		details.Set("detail", "")
	}
	var standard any = Undefined
	if hasReason {
		standard = reason
	}
	if n := choose(getProp(def, "reason"), getProp(def, "status")); !jsonv.IsUndefined(n) {
		details.Set("name", n)
	}
	if !jsonv.IsUndefined(code) {
		details.Set("code", code)
	}
	if !jsonv.IsUndefined(standard) {
		details.Set("standardName", standard)
	}
	o.Set("_details", details)
	var orig any = Undefined
	if r := getProp(def, "originalRequest"); jsonv.Truthy(r) {
		orig = NewRequest(r)
	}
	body := getProp(def, "body")
	var stream any = getProp(def, "stream")
	if jsonv.Truthy(body) && isObject(body) {
		stream = body
	}
	o.mergeDefined(
		jsonv.Pair{Key: "originalRequest", Value: orig},
		jsonv.Pair{Key: "status", Value: details.Value("name")},
		jsonv.Pair{Key: "code", Value: code},
		jsonv.Pair{Key: "headers", Value: NewHeaderList(o, getProp(def, "header"))},
		jsonv.Pair{Key: "body", Value: body},
		jsonv.Pair{Key: "stream", Value: stream},
		jsonv.Pair{Key: "cookies", Value: NewList(CookieClass, o, getProp(def, "cookie"))},
		jsonv.Pair{Key: "responseTime", Value: getProp(def, "responseTime")},
		jsonv.Pair{Key: "responseSize", Value: Undefined},
		jsonv.Pair{Key: "downloadedBytes", Value: getProp(def, "downloadedBytes")},
	)
	return o
}

// ---- Script, Event

// ScriptClass is Script.
var ScriptClass = &Class{Name: "Script"}

func init() { ScriptClass.New = NewScript }

var scriptNewline = regexp.MustCompile(`\r?\n`)

// NewScript is new Script(options).
func NewScript(def any) *Obj {
	o := newObj(ScriptClass)
	initProperty(o, def, true)
	if !jsonv.Truthy(def) {
		return o
	}
	switch def.(type) {
	case string, []any:
		def = jsonv.FromPairs(jsonv.Pair{Key: "exec", Value: def})
	}
	t := getProp(def, "type")
	if !jsonv.Truthy(t) {
		t = "text/javascript"
	}
	o.Set("type", t)
	o.Set("packages", getProp(def, "packages"))
	o.Set("requests", getProp(def, "requests"))
	if hasProp(def, "src") {
		o.Set("src", NewURL(getProp(def, "src")))
	}
	if !jsonv.Truthy(o.Get("src")) && hasProp(def, "exec") {
		switch e := getProp(def, "exec").(type) {
		case string:
			var lines []any
			for _, l := range scriptNewline.Split(e, -1) {
				lines = append(lines, l)
			}
			o.Set("exec", lines)
		case []any:
			o.Set("exec", e)
		default:
			o.Set("exec", Undefined)
		}
	}
	return o
}

// EventClass is Event.
var EventClass = &Class{Name: "Event"}

func init() { EventClass.New = NewEvent }

// NewEvent is new Event(definition).
func NewEvent(def any) *Obj {
	o := newObj(EventClass)
	initProperty(o, def, false)
	if !jsonv.Truthy(def) {
		return o
	}
	var result any = Undefined
	switch s := getProp(def, "script").(type) {
	case *Obj:
		result = s
	case []any, string:
		result = NewScript(jsonv.FromPairs(jsonv.Pair{Key: "exec", Value: s}))
	case *jsonv.Object:
		result = NewScript(s)
	}
	listen := getProp(def, "listen")
	if _, ok := listen.(string); !ok {
		listen = Undefined
	}
	o.mergeDefined(jsonv.Pair{Key: "listen", Value: listen}, jsonv.Pair{Key: "script", Value: result})
	return o
}

// NewEventList is new EventList(parent, populate).
func NewEventList(parent, populate any) *List { return NewList(EventClass, parent, populate) }

// ---- Version

var semverRe = regexp.MustCompile(`^v?(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-((?:0|[1-9]\d*|\d*[a-zA-Z-][a-zA-Z0-9-]*)(?:\.(?:0|[1-9]\d*|\d*[a-zA-Z-][a-zA-Z0-9-]*))*))?(?:\+([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$`)

// versionJSON is new Version(definition).toJSON().
func versionJSON(def any) any {
	out := jsonv.NewObject()
	set := func(k string, v any) {
		if !jsonv.IsUndefined(v) {
			out.Set(k, v)
		}
	}
	if s, ok := def.(string); ok {
		t := strings.TrimSpace(s)
		if len(s) <= 256 {
			if m := semverRe.FindStringSubmatch(t); m != nil {
				num := func(x string) float64 { f, _ := strconv.ParseFloat(x, 64); return f }
				version := m[1] + "." + m[2] + "." + m[3]
				pre := []string{}
				if m[4] != "" {
					pre = strings.Split(m[4], ".")
					version += "-" + m[4]
				}
				build := []string{}
				if m[5] != "" {
					build = strings.Split(m[5], ".")
				}
				set("raw", s)
				set("major", num(m[1]))
				set("minor", num(m[2]))
				set("patch", num(m[3]))
				if p := strings.Join(pre, ","); p != "" {
					set("prerelease", p)
				} else {
					set("prerelease", []any{})
				}
				if b := strings.Join(build, ","); b != "" {
					set("build", b)
				} else {
					set("build", []any{})
				}
				set("string", version)
				return out
			}
		}
	}
	// Not a version: its own fields.
	for _, k := range []string{"raw", "major", "minor", "patch"} {
		set(k, getProp(def, k))
	}
	for _, k := range []string{"prerelease", "build"} {
		v := getProp(def, k)
		if arr, ok := v.([]any); ok && len(arr) > 0 {
			parts := make([]string, len(arr))
			for i, e := range arr {
				parts[i] = arrayElemString(e)
			}
			v = strings.Join(parts, ",")
		}
		set(k, v)
	}
	set("string", getProp(def, "version"))
	return out
}

// ---- Item, ItemGroup, Collection

// ItemClass is Item.
var ItemClass = &Class{Name: "Item"}

// ItemGroupClass is ItemGroup.
var ItemGroupClass = &Class{Name: "ItemGroup"}

// itemOrGroup is ItemGroup._createNewGroupOrItem.
var itemOrGroup = &Class{Name: "ItemGroup._createNewGroupOrItem", Factory: true}

func init() {
	ItemClass.New = NewItem
	ItemGroupClass.New = NewItemGroup
	itemOrGroup.New = func(def any) *Obj {
		if o, ok := def.(*Obj); ok && (o.Class == ItemClass || o.Class == ItemGroupClass) {
			return o
		}
		if jsonv.Truthy(def) && jsonv.Truthy(getProp(def, "item")) {
			return NewItemGroup(def)
		}
		return NewItem(def)
	}
}

func objectOrUndefined(v any) any {
	if isObject(v) || v == nil {
		if _, isArr := v.([]any); isArr {
			return v
		}
		return v
	}
	return Undefined
}

// NewItem is new Item(definition).
func NewItem(def any) *Obj {
	o := newObj(ItemClass)
	initProperty(o, def, true)
	var req any = Undefined
	if jsonv.Truthy(def) {
		req = NewRequest(getProp(def, "request"))
	} else if !jsonv.IsUndefined(def) {
		req = def
	}
	var resp, ev, ppb any = Undefined, Undefined, Undefined
	if jsonv.Truthy(def) {
		resp, ev = getProp(def, "response"), getProp(def, "event")
		ppb = objectOrUndefined(getProp(def, "protocolProfileBehavior"))
	}
	o.mergeDefined(
		jsonv.Pair{Key: "request", Value: req},
		jsonv.Pair{Key: "responses", Value: NewList(ResponseClass, o, resp)},
		jsonv.Pair{Key: "events", Value: NewEventList(o, ev)},
		jsonv.Pair{Key: "protocolProfileBehavior", Value: CloneElement(ppb)},
	)
	return o
}

func initItemGroup(o *Obj, def any) {
	initProperty(o, def, true)
	var items, auth, ev, ppb any = Undefined, Undefined, Undefined, Undefined
	if jsonv.Truthy(def) {
		items, ev = getProp(def, "item"), getProp(def, "event")
		if a := getProp(def, "auth"); jsonv.Truthy(a) {
			auth = NewRequestAuth(a, nil)
		}
		ppb = objectOrUndefined(getProp(def, "protocolProfileBehavior"))
	}
	o.mergeDefined(
		jsonv.Pair{Key: "items", Value: NewList(itemOrGroup, o, items)},
		jsonv.Pair{Key: "auth", Value: auth},
		jsonv.Pair{Key: "events", Value: NewEventList(o, ev)},
		jsonv.Pair{Key: "protocolProfileBehavior", Value: CloneElement(ppb)},
	)
}

// NewItemGroup is new ItemGroup(definition).
func NewItemGroup(def any) *Obj {
	o := newObj(ItemGroupClass)
	initItemGroup(o, def)
	return o
}

// CollectionClass is Collection.
var CollectionClass = &Class{Name: "Collection"}

// SchemaURL is the schema of the collections toJSON writes.
const SchemaURL = "https://schema.getpostman.com/json/collection/v2.1.0/collection.json"

func init() {
	CollectionClass.New = NewCollection
	CollectionClass.ToJSON = func(o *Obj) any {
		out := BaseToJSON(o)
		info := jsonv.FromPairs(
			jsonv.Pair{Key: "_postman_id", Value: o.Get("id")},
			jsonv.Pair{Key: "name", Value: o.Get("name")},
			jsonv.Pair{Key: "version", Value: o.Get("version")},
			jsonv.Pair{Key: "schema", Value: SchemaURL},
		)
		if v, ok := o.Get("version").(*jsonv.Object); ok {
			info.Set("version", v)
		}
		out.Delete("id")
		out.Delete("name")
		out.Delete("version")
		if out.Has("description") {
			var d any = o.Get("description")
			if dd, ok := d.(*Description); ok {
				d = dd.ToJSON()
			}
			info.Set("description", d)
			out.Delete("description")
		}
		out.Set("info", info)
		return out
	}
}

// NewCollection is new Collection(definition).
func NewCollection(def any) *Obj {
	o := newObj(CollectionClass)
	initItemGroup(o, def)
	var vars any = Undefined
	if jsonv.Truthy(def) {
		vars = getProp(def, "variable")
	}
	var version any = Undefined
	if jsonv.Truthy(def) {
		if v := getProp(getProp(def, "info"), "version"); jsonv.Truthy(v) {
			version = versionJSON(v)
		}
	}
	o.assign(jsonv.Pair{Key: "variables", Value: NewVariableList(o, vars)}, jsonv.Pair{Key: "version", Value: version})
	return o
}
