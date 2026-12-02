package jsf

import (
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"faker"

	"mock/internal/jsonv"
)

var (
	fakerMethodsOnce sync.Once
	fakerMethods     map[string]bool
	fakerModules     map[string]bool
)

func loadFakerMethods() {
	fakerMethodsOnce.Do(func() {
		fakerMethods, fakerModules = map[string]bool{}, map[string]bool{}
		for _, m := range faker.Methods() {
			fakerMethods[m] = true
			mod, _, _ := strings.Cut(m, ".")
			fakerModules[mod] = true
		}
	})
}

// fakerKeyword is the proxy json-schema-faker builds for jsf.extend("faker"): the keyword's
// value names a faker method ("internet.email"), or is an object whose first key names it
// and whose value holds the arguments ({"number.int": {"max": 5}}, an array for several).
func (c *ctx) fakerKeyword(_ map[string]any, value any, _ *jsonv.Object, property string, root any) any {
	loadFakerMethods()
	fn := value
	var args []any
	if typeofObject(value) {
		ks := keys(value)
		if len(ks) == 0 {
			throwJS("TypeError", "Cannot read properties of undefined (reading 'split')")
		}
		fn = ks[0]
		if list, ok := get(value, ks[0]).([]any); ok {
			args = list
		} else {
			args = []any{get(value, ks[0])}
		}
	}
	name, ok := fn.(string)
	if !ok {
		throwJS("TypeError", "fn.split is not a function")
	}
	props := strings.Split(name, ".")
	switch {
	case len(props) == 1:
		// The faker object itself or a whole module: not a value json-schema-faker can use.
		return jsonv.Undefined{}
	case len(props) > 2:
		if !fakerModules[props[0]] {
			throwJS("TypeError", "Cannot read properties of undefined (reading '"+props[1]+"')")
		}
		return jsonv.Undefined{}
	}
	if !fakerMethods[name] {
		return jsonv.Undefined{}
	}
	tag := name
	if len(args) > 0 {
		parts := make([]string, len(args))
		for i, a := range args {
			a = template(a, root)
			s, ok := jsonv.Stringify(a)
			if !ok {
				s = "null"
			}
			parts[i] = s
		}
		tag += ":" + strings.Join(parts, ",")
	}
	out, err := c.g.faker.Generate(tag)
	if err != nil {
		throwJS("Error", err.Error())
	}
	v := fromGo(out)
	if o, ok := v.(*jsonv.Object); ok && o == nil {
		return jsonv.Undefined{}
	}
	_ = property
	return v
}

// fromGo turns a faker result into a jsonv value. A time.Time becomes its ISO string (a
// Date in faker.js, which JSON turns into the same string).
func fromGo(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		return x
	case bool:
		return x
	case float64:
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case int32:
		return float64(x)
	case uint64:
		return float64(x)
	case time.Time:
		return jsDate(float64(x.UnixMilli())).toISOString()
	case fmt.Stringer:
		return x.String()
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		out := make([]any, rv.Len())
		for i := range out {
			out[i] = fromGo(rv.Index(i).Interface())
		}
		return out
	case reflect.Map:
		o := jsonv.NewObject()
		ks := rv.MapKeys()
		sort.Slice(ks, func(i, j int) bool { return fmt.Sprint(ks[i]) < fmt.Sprint(ks[j]) })
		for _, k := range ks {
			o.Set(fmt.Sprint(k.Interface()), fromGo(rv.MapIndex(k).Interface()))
		}
		return o
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(rv.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return float64(rv.Uint())
	case reflect.Float32, reflect.Float64:
		return rv.Float()
	case reflect.String:
		return rv.String()
	case reflect.Bool:
		return rv.Bool()
	}
	return fmt.Sprint(v)
}

// resolveJSONPath is run.mjs's resolve(): schemas left with a jsonPath keyword take a value
// from the generated data (option resolveJsonPath).
func resolveJSONPath(c *ctx, obj any) any {
	values := map[string][]any{}
	return c.resolveJSONPathIn(obj, obj, values, "undefined")
}

func (c *ctx) resolveJSONPathIn(obj, data any, values map[string][]any, property string) any {
	switch x := obj.(type) {
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = c.resolveJSONPathIn(e, data, values, property)
		}
		return out
	case *jsonv.Object:
		if x == nil {
			return obj
		}
		if jp := x.Value("jsonPath"); jsonv.Truthy(jp) {
			params, isObj := jp.(*jsonv.Object)
			if !isObj {
				params = jsonv.FromPairs(jsonv.Pair{Key: "path", Value: jp})
			}
			or := func(a, b, def any) any {
				if jsonv.Truthy(a) {
					return a
				}
				if jsonv.Truthy(b) {
					return b
				}
				return def
			}
			params.Set("group", or(x.Value("group"), params.Value("group"), property))
			params.Set("cycle", or(x.Value("cycle"), params.Value("cycle"), false))
			params.Set("reverse", or(x.Value("reverse"), params.Value("reverse"), false))
			params.Set("count", or(x.Value("count"), params.Value("count"), 1.0))
			path := jsonv.ToString(params.Value("path"))
			key := jsonv.ToString(params.Value("group")) + "__" + path
			if _, ok := values[key]; !ok {
				found := jsonPath(path, data)
				if count := num(params.Value("count")); count > 1 {
					found = jsSlice(found, count)
				}
				values[key] = found
			}
			list := values[key]
			if jsonv.Truthy(params.Value("cycle")) || jsonv.Truthy(params.Value("reverse")) {
				if len(list) == 0 {
					return jsonv.Undefined{}
				}
				var v any
				if jsonv.Truthy(params.Value("reverse")) {
					v = list[len(list)-1]
					values[key] = append([]any{v}, list[:len(list)-1]...)
				} else {
					v = list[0]
					values[key] = append(append([]any{}, list[1:]...), v)
				}
				return v
			}
			return c.g.pickValue(list)
		}
		for _, k := range x.Keys() {
			x.Set(k, c.resolveJSONPathIn(x.Value(k), data, values, k))
		}
		return x
	}
	return obj
}

// jsonPath evaluates the JSONPath subset json-schema-faker schemas use ($, .name, ['name'],
// [n], *, ..) like jsonpath-plus, returning the matched values in document order.
func jsonPath(path string, data any) []any {
	tokens := jsonPathTokens(path)
	var out []any
	var trace func(expr []string, val any)
	walk := func(val any, f func(k string)) {
		switch v := val.(type) {
		case []any:
			for i := range v {
				f(strconv.Itoa(i))
			}
		case *jsonv.Object:
			if v != nil {
				for _, k := range v.Keys() {
					f(k)
				}
			}
		}
	}
	hasOwn := func(val any, k string) bool {
		switch v := val.(type) {
		case []any:
			i, err := strconv.Atoi(k)
			return err == nil && i >= 0 && i < len(v)
		case *jsonv.Object:
			return v != nil && v.Has(k)
		}
		return false
	}
	trace = func(expr []string, val any) {
		if len(expr) == 0 {
			out = append(out, val)
			return
		}
		loc, rest := expr[0], expr[1:]
		switch {
		case hasOwn(val, loc):
			trace(rest, get(val, loc))
		case loc == "*":
			walk(val, func(k string) { trace(rest, get(val, k)) })
		case loc == "..":
			trace(rest, val)
			walk(val, func(k string) {
				if typeofObject(get(val, k)) {
					trace(expr, get(val, k))
				}
			})
		}
	}
	if len(tokens) > 0 && tokens[0] == "$" {
		tokens = tokens[1:]
	}
	trace(tokens, data)
	if out == nil {
		out = []any{}
	}
	return out
}

func jsonPathTokens(path string) []string {
	var out []string
	i := 0
	for i < len(path) {
		switch {
		case path[i] == '$' && i == 0:
			out = append(out, "$")
			i++
		case strings.HasPrefix(path[i:], ".."):
			out = append(out, "..")
			i += 2
			if i < len(path) && path[i] != '[' {
				j := i
				for j < len(path) && path[j] != '.' && path[j] != '[' {
					j++
				}
				out = append(out, path[i:j])
				i = j
			}
		case path[i] == '.':
			i++
			j := i
			for j < len(path) && path[j] != '.' && path[j] != '[' {
				j++
			}
			out = append(out, path[i:j])
			i = j
		case path[i] == '[':
			end := strings.IndexByte(path[i:], ']')
			if end < 0 {
				return append(out, path[i:])
			}
			inner := strings.Trim(path[i+1:i+end], `'"`)
			out = append(out, inner)
			i += end + 1
		default:
			j := i
			for j < len(path) && path[j] != '.' && path[j] != '[' {
				j++
			}
			out = append(out, path[i:j])
			i = j
		}
	}
	return out
}
