package discovery

// The libraries the converter uses, for the values it uses them on: json-schema-
// compatibility 1.1.0 (v4), jsonpath 1.1.1 (apply with "$..*[name]"), traverse 0.6.6
// (forEach) and lodash 4.17.21 (merge).

import (
	"math"
	"sort"
	"strconv"

	"mock/internal/jsonv"
)

// jsonCompatV4 is json-schema-compatibility's v4 (convert3to4): it rewrites JSON Schema
// draft 3 as draft 4, in place.
func jsonCompatV4(obj any) any {
	switch o := obj.(type) {
	case nil, undefined:
		get(o, "type")
	case []any:
		for i := range o {
			o[i] = compatChild(o[i])
		}
	case *jsonv.Object:
		compatObject(o)
	}
	return obj
}

// compatChild is what the loop at the end of convert3to4 does with a value.
func compatChild(v any) any {
	switch x := v.(type) {
	case []any:
		for i := range x {
			x[i] = jsonCompatV4(x[i])
		}
		return x
	case *jsonv.Object, nil:
		return jsonCompatV4(x)
	}
	return v
}

func compat3to4Type(types any, always bool) any {
	list, ok := types.([]any)
	if !ok {
		list = []any{types}
	}
	needs := always
	result := []any{}
	for _, e := range list {
		if typeOf(e) == "object" {
			result = append(result, e)
			needs = true
		} else {
			result = append(result, jsonv.FromPairs(jsonv.Pair{Key: "type", Value: e}))
		}
	}
	if !needs {
		return false
	}
	return result
}

func compatObject(obj *jsonv.Object) {
	if t := obj.Value("type"); jsonv.Truthy(t) {
		if _, isStr := t.(string); !isStr {
			if anyOf := compat3to4Type(t, false); jsonv.Truthy(anyOf) {
				obj.Set("anyOf", anyOf)
				obj.Delete("type")
			}
		} else if t == "any" {
			obj.Delete("type")
		}
	}
	if ext := obj.Value("extends"); jsonv.Truthy(ext) {
		allOf, ok := ext.([]any)
		if !ok {
			allOf = []any{ext}
		}
		obj.Set("allOf", allOf)
		obj.Delete("extends")
	}
	if dis := obj.Value("disallow"); jsonv.Truthy(dis) {
		if s, ok := dis.(string); ok {
			obj.Set("not", jsonv.FromPairs(jsonv.Pair{Key: "type", Value: s}))
		} else {
			obj.Set("not", jsonv.FromPairs(jsonv.Pair{Key: "anyOf", Value: compat3to4Type(dis, true)}))
		}
		obj.Delete("disallow")
	}
	if props := obj.Value("properties"); jsonv.Truthy(props) {
		required, _ := obj.Value("required").([]any)
		if required == nil {
			required = []any{}
		}
		for _, key := range forInKeys(props) {
			sub, ok := eachValue(props, key).(*jsonv.Object)
			if !ok {
				continue
			}
			if r, isBool := sub.Value("required").(bool); isBool {
				if r {
					required = append(required, key)
				}
				sub.Delete("required")
			}
		}
		if len(required) > 0 {
			obj.Set("required", required)
		}
	}
	if deps, ok := obj.Value("dependencies").(*jsonv.Object); ok {
		for _, key := range deps.Keys() {
			if s, isStr := deps.Value(key).(string); isStr {
				deps.Set(key, []any{s})
			}
		}
	}
	if _, isBool := obj.Value("required").(bool); isBool {
		obj.Delete("required")
	}
	if d, ok := obj.Get("divisibleBy"); ok && !jsonv.IsUndefined(d) {
		obj.Set("multipleOf", d)
		obj.Delete("divisibleBy")
	}
	for _, key := range append([]string(nil), obj.Keys()...) {
		v := obj.Value(key)
		switch key {
		case "properties", "patternProperties", "dependencies":
			switch sub := v.(type) {
			case *jsonv.Object:
				for _, k := range append([]string(nil), sub.Keys()...) {
					sub.Set(k, jsonCompatV4(sub.Value(k)))
				}
			case []any:
				for i := range sub {
					sub[i] = jsonCompatV4(sub[i])
				}
			}
		case "enum":
		default:
			switch x := v.(type) {
			case []any:
				for i := range x {
					x[i] = jsonCompatV4(x[i])
				}
			case *jsonv.Object, nil:
				obj.Set(key, jsonCompatV4(x))
			}
		}
	}
}

// jpApply is jsonpath's apply(root, '$..*["name"]', fn): every property name of every
// object below root is replaced by fn of its value, deepest first.
func jpApply(root any, name string, fn func(any) any) {
	type match struct {
		parent *jsonv.Object
		depth  int
	}
	var matches []match
	var partials []match // the descendants, in jsonpath's order, as (value, depth)
	var values []any
	var descend func(v any, depth int)
	descend = func(v any, depth int) {
		switch x := v.(type) {
		case []any:
			for _, e := range x {
				values = append(values, e)
				partials = append(partials, match{depth: depth + 1})
			}
			for _, e := range x {
				descend(e, depth+1)
			}
		case *jsonv.Object:
			keys := append([]string(nil), x.Keys()...)
			for _, k := range keys {
				values = append(values, x.Value(k))
				partials = append(partials, match{depth: depth + 1})
			}
			for _, k := range keys {
				descend(x.Value(k), depth+1)
			}
		}
	}
	descend(root, 0)
	for i, v := range values {
		if o, ok := v.(*jsonv.Object); ok && o.Has(name) {
			matches = append(matches, match{parent: o, depth: partials[i].depth + 1})
		}
	}
	sort.SliceStable(matches, func(i, j int) bool { return matches[i].depth > matches[j].depth })
	for _, m := range matches {
		m.parent.Set(name, fn(m.parent.Value(name)))
	}
}

// walkState is traverse's context (this) in forEach callbacks.
type walkState struct {
	node   any
	key    string
	parent *walkState
	root   bool
}

// update is this.update(x).
func (s *walkState) update(x any) {
	if !s.root {
		s.parent.set(s.key, x)
	}
	s.node = x
}

// set writes a child of this node.
func (s *walkState) set(key string, x any) {
	switch n := s.node.(type) {
	case *jsonv.Object:
		n.Set(key, x)
	case []any:
		i, _ := strconv.Atoi(key)
		if i < len(n) {
			n[i] = x
		}
	}
}

// remove is this.remove(): delete from an object, splice from an array.
func (s *walkState) remove() {
	p := s.parent
	switch n := p.node.(type) {
	case *jsonv.Object:
		n.Delete(s.key)
	case []any:
		i, _ := strconv.Atoi(s.key)
		if i < len(n) {
			nn := append(n[:i:i], n[i+1:]...)
			p.node = nn
			if !p.root {
				p.parent.set(p.key, nn)
			}
		}
	}
}

// traverse is traverse(root).forEach(cb): pre-order, with the keys of a node taken before
// cb runs (again if cb replaced the node).
func traverse(root any, cb func(*walkState)) {
	var walk func(s *walkState)
	walk = func(s *walkState) {
		before := s.node
		keys := containerKeys(s.node)
		cb(s)
		if !sameNode(before, s.node) {
			keys = containerKeys(s.node)
		}
		if keys == nil {
			return
		}
		for _, k := range keys {
			walk(&walkState{node: childOf(s.node, k), key: k, parent: s})
		}
	}
	walk(&walkState{node: root, root: true})
}

func containerKeys(v any) []string {
	switch v.(type) {
	case *jsonv.Object, []any:
		return append([]string(nil), objectKeys(v)...)
	}
	return nil
}

func childOf(v any, k string) any {
	return eachValue(v, k)
}

func sameNode(a, b any) bool {
	switch x := a.(type) {
	case *jsonv.Object:
		y, ok := b.(*jsonv.Object)
		return ok && x == y
	case []any:
		y, ok := b.([]any)
		return ok && len(x) == len(y) && (len(x) == 0 || &x[0] == &y[0])
	case float64:
		y, ok := b.(float64)
		return ok && (x == y || math.IsNaN(x) && math.IsNaN(y))
	}
	return a == b
}

// merge is _.merge(object, source) for JSON values: plain objects and arrays merge
// recursively (arrays by index), undefined does not overwrite a value.
func merge(object, source any) any {
	for _, key := range containerKeys(source) {
		srcValue := eachValue(source, key)
		objValue := eachValue(object, key)
		switch src := srcValue.(type) {
		case []any:
			var nv any
			if arr, ok := objValue.([]any); ok {
				nv = arr
			} else {
				nv = []any{}
			}
			object = assignMergeValue(object, key, merge(nv, src))
		case *jsonv.Object:
			nv := objValue
			switch objValue.(type) {
			case *jsonv.Object, []any:
			default:
				nv = jsonv.NewObject()
			}
			object = assignMergeValue(object, key, merge(nv, src))
		default:
			object = assignMergeValue(object, key, srcValue)
		}
	}
	return object
}

func assignMergeValue(object any, key string, value any) any {
	cur := eachValue(object, key)
	exists := false
	switch o := object.(type) {
	case *jsonv.Object:
		exists = o.Has(key)
	case []any:
		i, _ := strconv.Atoi(key)
		exists = i < len(o)
	}
	if jsonv.IsUndefined(value) {
		if exists {
			return object
		}
	} else if _, isArr := value.([]any); !isArr && sameNode(cur, value) && exists {
		return object
	}
	switch o := object.(type) {
	case *jsonv.Object:
		o.Set(key, value)
	case []any:
		i, _ := strconv.Atoi(key)
		for len(o) <= i {
			o = append(o, undef)
		}
		o[i] = value
		return o
	}
	return object
}
