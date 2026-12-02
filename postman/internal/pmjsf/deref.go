package pmjsf

// The deref 0.7 bundled in openapi-to-postmanv2's json-schema-faker (with Postman's
// structure-sharing changes): a schema is cloned, ids and $refs are made absolute, and
// $refs are resolved against the schema itself.

import (
	"regexp"
	"strings"

	"mock/internal/js"
	"mock/internal/jsonv"
	"mock/postman/internal/jsrt"
)

var urlRe = regexp.MustCompile(`^([^:/?#]+:)?(?://(?:([^:@]*)(?::([^:@]*))?@)?(([^:/?#]*)(?::(\d*))?))?([^?#]*)(\?[^#]*)?(#[\s\S]*)?`)

type urlUtils struct {
	href, protocol, username, password, host, hostname, port, pathname, search, hash string
}

func isJSSpace(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\v', '\f', '\r', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

func parseURLUtils(url string, baseURL *string) urlUtils {
	url = strings.TrimPrefix(url, "./")
	m := urlRe.FindStringSubmatch(strings.TrimFunc(url, isJSSpace))
	u := urlUtils{href: m[0], protocol: m[1], username: m[2], password: m[3], host: m[4], hostname: m[5], port: m[6], pathname: m[7], search: m[8], hash: m[9]}
	if baseURL != nil {
		base := parseURLUtils(*baseURL, nil)
		flag := u.protocol == "" && u.host == "" && u.username == ""
		if flag && u.pathname == "" && u.search == "" {
			u.search = base.search
		}
		if flag && !strings.HasPrefix(u.pathname, "/") {
			if u.pathname != "" {
				u.pathname = base.pathname[:strings.LastIndex(base.pathname, "/")+1] + u.pathname
			} else {
				u.pathname = base.pathname
			}
		}
		var output []string
		for _, p := range segmentRe.FindAllString(u.pathname, -1) {
			if p == "/.." {
				if len(output) > 0 {
					output = output[:len(output)-1]
				}
			} else {
				output = append(output, p)
			}
		}
		u.pathname = strings.Join(output, "")
		if u.pathname == "" {
			u.pathname = "/"
		}
		if flag {
			u.port, u.hostname, u.host, u.password, u.username = base.port, base.hostname, base.host, base.password, base.username
		}
		if u.protocol == "" {
			u.protocol = base.protocol
		}
		href := u.protocol
		if u.host != "" {
			href += "//"
		}
		if u.username != "" {
			href += u.username
			if u.password != "" {
				href += ":" + u.password
			}
			href += "@"
		}
		u.href = href + u.host + u.pathname + u.search + u.hash
	}
	return u
}

var segmentRe = regexp.MustCompile(`/?[^/]+`)

func isURL(path any) bool {
	s, ok := path.(string)
	return ok && urlSchemeRe.MatchString(s)
}

var urlSchemeRe = regexp.MustCompile(`^\w+://`)

// resolveURL is deref's helpers.resolveURL; a nil base is the default one.
func resolveURL(base any, href string) string {
	b, ok := base.(string)
	if !ok || b == "" {
		b = "http://json-schema.org/schema#"
	}
	h := parseURLUtils(href, &b)
	bu := parseURLUtils(b, nil)
	if bu.hash != "" && h.hash == "" {
		return h.href + bu.hash
	}
	return h.href
}

func getDocumentURI(uri any) any {
	s, ok := uri.(string)
	if !ok {
		return false
	}
	return strings.SplitN(s, "#", 2)[0]
}

func isKeyword(prop string) bool { return prop == "enum" || prop == "default" || prop == "required" }

// refs is deref's $ref.refs: schemas by id, in insertion order.
type refs struct {
	keys []string
	m    map[string]any
}

func (r *refs) get(k string) any {
	if v, ok := r.m[k]; ok {
		return v
	}
	return jsrt.Undefined
}

func (r *refs) set(k string, v any) {
	if _, ok := r.m[k]; !ok {
		r.keys = append(r.keys, k)
	}
	r.m[k] = v
}

// pointerGet is findReference's get: the JSON pointer after '#' in path, within obj.
func pointerGet(obj any, path string) any {
	parts := strings.Split(strings.SplitN(path+"#", "#", 3)[1], "/")[1:]
	for _, p := range parts {
		dec, err := js.DecodeURIComponent(js.S(p))
		if err != nil {
			jsrt.Throw("URIError", "URI malformed")
		}
		key := dec.String()
		key = strings.ReplaceAll(strings.ReplaceAll(key, "~1", "/"), "~0", "~")
		v := jsrt.Prop(obj, key)
		if jsrt.IsUndef(v) {
			if obj == nil {
				jsrt.Throw("TypeError", "Cannot read properties of null")
			}
			jsrt.Throw("Error", "JSON pointer not found: "+path)
		}
		obj = v
	}
	return obj
}

// findReference is deref's find(id, refs, filter); filter is ignoreMissingRefs' callback
// (nil when there is none).
func findReference(id string, r *refs, filter func() any) any {
	target := r.get(id)
	if !jsrt.Truthy(target) {
		if parts := strings.SplitN(id, "#", 2); len(parts) == 2 {
			target = r.get(parts[1])
		} else {
			target = r.get("undefined")
		}
	}
	if !jsrt.Truthy(target) {
		if doc, ok := getDocumentURI(id).(string); ok {
			target = r.get(doc)
		}
	}
	err := jsrt.Catch(func() {
		if jsrt.Truthy(target) {
			if strings.Contains(id, "#/") {
				target = pointerGet(target, id)
			}
		} else {
			for _, key := range r.keys {
				rid := jsrt.Prop(r.m[key], "id")
				if resolveURL(rid, id) == jsrt.ToString(rid) {
					target = r.m[key]
					break
				}
			}
		}
	})
	if err != nil {
		if filter != nil {
			target = filter()
		} else {
			panic(err)
		}
	}
	if !jsrt.Truthy(target) {
		jsrt.Throw("Error", "Reference not found: "+id)
	}
	for {
		ref, ok := jsrt.Prop(target, "$ref").(string)
		if !ok || ref == "" {
			if v := jsrt.Prop(target, "$ref"); !jsrt.Truthy(v) {
				break
			}
			jsrt.Throw("TypeError", "id.split is not a function")
		}
		target = findReference(ref, r, nil)
	}
	return target
}

// deepExtend is deep-extend's deepExtend(target, obj).
func deepExtend(target *jsonv.Object, obj any) *jsonv.Object {
	o, ok := jsrt.Obj(obj)
	if !ok {
		return target
	}
	for _, key := range o.Keys() {
		src := target.Value(key)
		val := o.Value(key)
		if vo, isObj := val.(*jsonv.Object); isObj && vo == target {
			continue
		}
		switch v := val.(type) {
		case *jsonv.Object:
			if so, ok := src.(*jsonv.Object); ok && so != nil {
				target.Set(key, deepExtend(so, v))
			} else {
				target.Set(key, deepExtend(jsonv.NewObject(), v))
			}
		case []any:
			target.Set(key, deepCloneArray(v))
		default:
			if v == nil {
				target.Set(key, nil)
			} else {
				target.Set(key, val)
			}
		}
	}
	return target
}

func deepCloneArray(arr []any) []any {
	out := make([]any, len(arr))
	for i, item := range arr {
		switch v := item.(type) {
		case []any:
			out[i] = deepCloneArray(v)
		case *jsonv.Object:
			out[i] = deepExtend(jsonv.NewObject(), v)
		default:
			out[i] = item
		}
	}
	return out
}

// copyState is the accumulator deref's copy threads through: $refs seen, and the shared
// copies when sub-schemas are reused.
type copyState struct {
	seenRef map[string]bool
	shared  map[any]any // nil unless reuseIdenticalSubSchemas
}

func identity(v any) any {
	switch x := v.(type) {
	case *jsonv.Object:
		return x
	case []any:
		if len(x) > 0 {
			return &x[0]
		}
	}
	return nil
}

func (g *Generator) copySchema(st *copyState, obj any, r *refs, parent any, resolve bool, callback func() any) any {
	o, isObj := obj.(*jsonv.Object)
	ref, hasRef := jsrt.Prop(obj, "$ref").(string)
	canShare := st.shared != nil && !hasRef
	if canShare {
		if id := identity(obj); id != nil {
			if reused, ok := st.shared[id]; ok {
				return reused
			}
		}
	}
	if hasRef && isObj {
		base := getDocumentURI(ref)
		local := strings.Contains(ref, "#/")
		if local || (resolve && base != parent) {
			fixed := findReference(ref, r, callback)
			deepExtend(o, fixed)
			o.Delete("$ref")
			o.Delete("id")
		}
		if st.seenRef[ref] {
			return obj
		}
		st.seenRef[ref] = true
	}
	var result any
	switch x := obj.(type) {
	case *jsonv.Object:
		target := jsonv.NewObject()
		for _, prop := range x.Keys() {
			v := x.Value(prop)
			if jsrt.IsObject(v) && !isKeyword(prop) {
				target.Set(prop, g.copySchema(st, v, r, parent, resolve, callback))
			} else {
				target.Set(prop, v)
			}
		}
		result = target
	case []any:
		target := make([]any, len(x))
		for i, v := range x {
			if jsrt.IsObject(v) {
				target[i] = g.copySchema(st, v, r, parent, resolve, callback)
			} else {
				target[i] = v
			}
		}
		result = target
	default:
		return obj
	}
	if canShare {
		if id := identity(obj); id != nil {
			st.shared[id] = result
		}
	}
	return result
}

// cloneObj is deref's clone(obj, seen, shared): it throws on cycles.
func cloneObj(obj any, seen []any, shared map[any]any) any {
	id := identity(obj)
	for _, s := range seen {
		if id != nil && s == id {
			jsrt.Throw("Error", "unable dereference circular structures")
		}
	}
	if !jsrt.IsObject(obj) {
		return obj
	}
	if shared != nil && id != nil {
		if reused, ok := shared[id]; ok {
			return reused
		}
	}
	seen = append(append([]any(nil), seen...), id)
	var target any
	switch x := obj.(type) {
	case []any:
		t := make([]any, len(x))
		for i, v := range x {
			t[i] = cloneObj(v, seen, shared)
		}
		target = t
	case *jsonv.Object:
		t := jsonv.NewObject()
		for _, k := range x.Keys() {
			t.Set(k, cloneObj(x.Value(k), seen, shared))
		}
		target = t
	}
	if shared != nil && id != nil {
		shared[id] = target
	}
	return target
}

// expand is deref's expand: ids and $refs made absolute; push is called for every node.
func expand(obj any, parent string, push func(any)) {
	if o, ok := obj.(*jsonv.Object); ok && o != nil {
		id := "#"
		if s, ok := o.Value("id").(string); ok {
			id = s
		}
		if !isURL(id) {
			var b any = parent
			if parent == id {
				b = nil
			}
			id = resolveURL(b, id)
		}
		if ref, ok := o.Value("$ref").(string); ok && !isURL(ref) {
			o.Set("$ref", resolveURL(id, ref))
		}
		if _, ok := o.Value("id").(string); ok {
			o.Set("id", id)
			parent = id
		}
	}
	switch x := obj.(type) {
	case *jsonv.Object:
		for _, key := range x.Keys() {
			v := x.Value(key)
			if jsrt.IsObject(v) && !isKeyword(key) {
				expand(v, parent, push)
			}
		}
	case []any:
		for _, v := range x {
			if jsrt.IsObject(v) {
				expand(v, parent, push)
			}
		}
	}
	if push != nil {
		push(obj)
	}
}

var schemaURIs = []string{"http://json-schema.org/schema#", "http://json-schema.org/draft-04/schema#"}

// deref is jsf's $(schema, {}, true): the schema normalized and its $refs resolved.
func (g *Generator) deref(schema any) any {
	if !jsrt.IsObject(schema) {
		jsrt.Throw("Error", "schema must be an object")
	}
	r := &refs{m: map[string]any{}}
	push := func(ref any) {
		id, ok := jsrt.Prop(ref, "id").(string)
		if !ok {
			return
		}
		full := trimSlashHash(resolveURL(nil, id))
		if strings.Contains(full, "#") {
			parts := strings.SplitN(full, "#", 2)
			if strings.HasPrefix(parts[1], "/") {
				full = parts[0]
			} else if parts[1] != "" {
				full = parts[1]
			} else {
				full = parts[0]
			}
		}
		if !jsrt.Truthy(r.get(full)) {
			r.set(full, ref)
		}
	}
	// normalizeSchema
	var shared map[any]any
	if g.ReuseIdenticalSubSchemas {
		shared = map[any]any{}
	}
	cp := cloneObj(schema, nil, shared)
	if s := jsrt.Prop(cp, "$schema"); jsrt.Truthy(s) {
		if str, ok := s.(string); !ok || (str != schemaURIs[0] && str != schemaURIs[1]) {
			jsrt.Throw("Error", "Unsupported schema version (v4 only)")
		}
	}
	var baseSchema any = jsrt.Prop(cp, "$schema")
	if !jsrt.Truthy(baseSchema) {
		baseSchema = schemaURIs[0]
	}
	base := resolveURL(baseSchema, "")
	idv := jsrt.Prop(cp, "id")
	if !jsrt.Truthy(idv) {
		idv = "#"
	}
	expand(cp, resolveURL(idv, base), push)
	if o, ok := cp.(*jsonv.Object); ok && !jsrt.Truthy(o.Value("id")) {
		o.Set("id", base)
	}
	push(cp)
	// resolveSchema
	fixedID := resolveURL(jsrt.Prop(cp, "$schema"), jsrt.ToString(jsrt.Prop(cp, "id")))
	parent := getDocumentURI(fixedID)
	st := &copyState{seenRef: map[string]bool{}}
	if g.ReuseIdenticalSubSchemas {
		st.shared = map[any]any{}
	}
	callback := func() any {
		// ignoreMissingRefs: a missing reference is an empty schema
		return jsonv.NewObject()
	}
	return g.copySchema(st, cp, r, parent, true, callback)
}

// trimSlashHash is .replace(/\/#?$/, ”).
func trimSlashHash(s string) string {
	if strings.HasSuffix(s, "/#") {
		return s[:len(s)-2]
	}
	return strings.TrimSuffix(s, "/")
}
