package data

// The value model. Records hold JavaScript-like values: nil (null), Undefined, bool,
// float64, string, []any and *Object (an ordered plain object), plus two kinds of nodes
// the library places in them: *Record (an object carrying a primary key, like a record
// with its internal symbols) and *Relation (a relational getter).

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"mock/internal/jsonv"
)

// Object is a plain object that keeps JavaScript's property order.
type Object = jsonv.Object

// Undefined is JavaScript's undefined: Lookup reports it as a missing value.
type Undefined = jsonv.Undefined

var undefined any = jsonv.Undefined{}

func isUndefined(v any) bool { return jsonv.IsUndefined(v) }

func isNullish(v any) bool { return v == nil || isUndefined(v) }

// normalize turns a Go value into the value model: numbers become float64, maps become
// objects (keys sorted), slices become []any, structs and json.Marshalers go through
// encoding/json (keeping field order). Records and relations are kept as they are.
func normalize(v any) any {
	switch x := v.(type) {
	case nil, bool, string, float64, Undefined, *Record, *Relation:
		return v
	case *Object:
		if x == nil {
			return nil
		}
		o := &Object{}
		for _, k := range x.Keys() {
			o.Set(k, normalize(x.Value(k)))
		}
		return o
	case []any:
		out := newArray(len(x))
		for i, e := range x {
			out[i] = normalize(e)
		}
		return out
	case map[string]any:
		if x == nil {
			return nil
		}
		return normalizeMap(reflect.ValueOf(x))
	case int:
		return float64(x)
	case int8:
		return float64(x)
	case int16:
		return float64(x)
	case int32:
		return float64(x)
	case int64:
		return float64(x)
	case uint:
		return float64(x)
	case uint8:
		return float64(x)
	case uint16:
		return float64(x)
	case uint32:
		return float64(x)
	case uint64:
		return float64(x)
	case float32:
		return float64(x)
	case json.Number:
		f, _ := x.Float64()
		return f
	case json.RawMessage:
		out, err := jsonv.Parse(string(x))
		if err != nil {
			return string(x)
		}
		return out
	case Cond:
		return normalizeMap(reflect.ValueOf(map[string]any(x)))
	case time.Time:
		// A date stays a date (a schema may make one, as z.coerce.date does).
		return x
	}
	if _, ok := v.(json.Marshaler); ok {
		return viaJSON(v)
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Map:
		if rv.Type().Key().Kind() == reflect.String {
			if rv.IsNil() {
				return nil
			}
			return normalizeMap(rv)
		}
	case reflect.Slice, reflect.Array:
		out := newArray(rv.Len())
		for i := range out {
			out[i] = normalize(rv.Index(i).Interface())
		}
		return out
	case reflect.Struct:
		return viaJSON(v)
	case reflect.Pointer:
		if rv.IsNil() {
			return nil
		}
		return normalize(rv.Elem().Interface())
	case reflect.String:
		return rv.String()
	case reflect.Bool:
		return rv.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(rv.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return float64(rv.Uint())
	case reflect.Float32, reflect.Float64:
		return rv.Float()
	}
	return v
}

func normalizeMap(rv reflect.Value) *Object {
	keys := make([]string, 0, rv.Len())
	for _, k := range rv.MapKeys() {
		keys = append(keys, k.String())
	}
	sort.Strings(keys)
	o := &Object{}
	for _, k := range keys {
		o.Set(k, normalize(rv.MapIndex(reflect.ValueOf(k).Convert(rv.Type().Key())).Interface()))
	}
	return o
}

func viaJSON(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		return v
	}
	out, err := jsonv.Parse(string(b))
	if err != nil {
		return v
	}
	return out
}

// isPlainObject is es-toolkit's isPlainObject: objects and records whose root is an
// object.
func isPlainObject(v any) bool {
	switch x := v.(type) {
	case *Object:
		return x != nil
	case *Record:
		_, ok := x.value.(*Object)
		return ok
	}
	return false
}

// isRecordValue is the isRecord util: a value carrying a primary key.
func isRecordValue(v any) bool {
	r, ok := v.(*Record)
	return ok && r != nil
}

// isDraftableValue is mutative's isDraftable: plain objects (records included) and arrays.
func isDraftableValue(v any) bool {
	switch x := v.(type) {
	case *Object:
		return x != nil
	case []any:
		return true
	case *Record:
		return x != nil
	}
	return false
}

// pathKey is a property key: a string, or an int for an array index.
type pathKey = any

func keyString(k pathKey) string {
	switch x := k.(type) {
	case string:
		return x
	case int:
		return strconv.Itoa(x)
	}
	return fmt.Sprint(k)
}

// arrayIndex reads an array index out of a key.
func arrayIndex(k pathKey) (int, bool) {
	switch x := k.(type) {
	case int:
		return x, x >= 0
	case string:
		if x == "" || len(x) > 10 || (len(x) > 1 && x[0] == '0') {
			return 0, false
		}
		n, err := strconv.Atoi(x)
		if err != nil || n < 0 {
			return 0, false
		}
		return n, true
	case float64:
		if x >= 0 && x == math.Trunc(x) && x < math.MaxInt32 {
			return int(x), true
		}
	}
	return 0, false
}

// ParsePath splits a dot-separated path ("address.city", "posts.0.title"); the empty
// string is the root.
func ParsePath(path string) []any {
	if path == "" {
		return nil
	}
	parts := strings.Split(path, ".")
	out := make([]any, len(parts))
	for i, p := range parts {
		out[i] = p
	}
	return out
}

func pathString(path []any) string {
	parts := make([]string, len(path))
	for i, k := range path {
		parts[i] = keyString(k)
	}
	return strings.Join(parts, ".")
}

func stringPath(path []string) []any {
	out := make([]any, len(path))
	for i, k := range path {
		out[i] = k
	}
	return out
}

// prop is a property read, v[key], with relational getters resolved. ok is false for
// undefined.
func prop(v any, key pathKey) (any, bool) {
	switch x := v.(type) {
	case *Record:
		if arr, isArr := x.value.([]any); isArr {
			if _, isIdx := arrayIndex(key); !isIdx && keyString(key) != "length" {
				out, ok := getOwn(x.arrayProps, keyString(key))
				return out, ok
			}
			return prop(arr, key)
		}
		return prop(x.value, key)
	case *Object:
		if x == nil {
			return undefined, false
		}
		return getOwn(x, keyString(key))
	case []any:
		if keyString(key) == "length" {
			return float64(len(x)), true
		}
		if i, ok := arrayIndex(key); ok && i < len(x) {
			e := x[i]
			return e, !isUndefined(e)
		}
	case string:
		if keyString(key) == "length" {
			return float64(len(utf16.Encode([]rune(x)))), true
		}
		if i, ok := arrayIndex(key); ok {
			units := utf16.Encode([]rune(x))
			if i < len(units) {
				return string(utf16.Decode(units[i : i+1])), true
			}
		}
	}
	return undefined, false
}

func getOwn(o *Object, k string) (any, bool) {
	if o == nil {
		return undefined, false
	}
	e, ok := o.Get(k)
	if !ok {
		return undefined, false
	}
	if rel, isRel := e.(*Relation); isRel {
		e = rel.get()
	}
	return e, !isUndefined(e)
}

// hasOwn is Object.hasOwn.
func hasOwn(v any, key pathKey) bool {
	switch x := v.(type) {
	case *Record:
		if arr, isArr := x.value.([]any); isArr {
			if _, isIdx := arrayIndex(key); !isIdx && keyString(key) != "length" {
				return x.arrayProps.Has(keyString(key))
			}
			return hasOwn(arr, key)
		}
		return hasOwn(x.value, key)
	case *Object:
		return x != nil && x.Has(keyString(key))
	case []any:
		if keyString(key) == "length" {
			return true
		}
		i, ok := arrayIndex(key)
		return ok && i < len(x)
	}
	return false
}

// getPath is es-toolkit's get(object, path).
func getPath(v any, path []any) (any, bool) {
	if len(path) == 0 {
		return v, !isUndefined(v)
	}
	cur := v
	for _, k := range path {
		next, ok := prop(cur, k)
		if !ok {
			return undefined, false
		}
		cur = next
	}
	return cur, true
}

// ownKeys lists an object's property names in order (array indices for arrays).
func ownKeys(v any) []string {
	switch x := v.(type) {
	case *Record:
		return ownKeys(x.value)
	case *Object:
		return x.Keys()
	case []any:
		out := make([]string, len(x))
		for i := range x {
			out[i] = strconv.Itoa(i)
		}
		return out
	}
	return nil
}

// strictEqual is ===.
func strictEqual(a, b any) bool {
	switch x := a.(type) {
	case float64:
		y, ok := b.(float64)
		return ok && x == y
	case []any:
		y, ok := b.([]any)
		return ok && sameSlice(x, y)
	case nil, bool, string, Undefined, *Object, *Record, *Relation:
		if reflect.TypeOf(a) != reflect.TypeOf(b) {
			return false
		}
		return a == b
	}
	ta, tb := reflect.TypeOf(a), reflect.TypeOf(b)
	if ta != tb || !ta.Comparable() {
		return false
	}
	return a == b
}

// objectIs is Object.is, which mutative's isEqual is.
func objectIs(a, b any) bool {
	if x, ok := a.(float64); ok {
		y, ok := b.(float64)
		if !ok {
			return false
		}
		if x == y {
			return x != 0 || math.Signbit(x) == math.Signbit(y)
		}
		return math.IsNaN(x) && math.IsNaN(y)
	}
	return strictEqual(a, b)
}

// newArray makes an array with its own storage, even when empty, so that it has an
// identity (sameSlice): two arrays are the same when they share storage and length.
func newArray(n int) []any { return make([]any, n, max(n, 1)) }

// sameSlice tells whether two slices are the same array (JavaScript identity). Empty
// arrays without storage of their own (not made by newArray) are never the same.
func sameSlice(a, b []any) bool {
	if len(a) != len(b) || cap(a) == 0 || cap(b) == 0 {
		return false
	}
	return &a[:1][0] == &b[:1][0]
}

// plainValue resolves a value into plain objects and arrays: records become objects with
// their relations resolved. A record met again on the same branch (a cycle) is cut with
// undefined.
func plainValue(v any) any {
	return plainWith(v, map[*Record]bool{})
}

func plainWith(v any, active map[*Record]bool) any {
	switch x := v.(type) {
	case *Record:
		if active[x] {
			return undefined
		}
		active[x] = true
		defer delete(active, x)
		return plainWith(x.value, active)
	case *Relation:
		return plainWith(x.get(), active)
	case *Object:
		o := &Object{}
		for _, k := range x.Keys() {
			o.Set(k, plainWith(x.Value(k), active))
		}
		return o
	case []any:
		out := newArray(len(x))
		for i, e := range x {
			out[i] = plainWith(e, active)
		}
		return out
	}
	return v
}

// jsonReady replaces values JSON has no form for: dates become ISO strings (as Date's
// toJSON makes them), other Go values go through encoding/json.
func jsonReady(v any) any {
	switch x := v.(type) {
	case nil, bool, float64, string, Undefined:
		return v
	case time.Time:
		return x.UTC().Format("2006-01-02T15:04:05.000Z")
	case *Object:
		o := &Object{}
		for _, k := range x.Keys() {
			o.Set(k, jsonReady(x.Value(k)))
		}
		return o
	case []any:
		out := newArray(len(x))
		for i, e := range x {
			out[i] = jsonReady(e)
		}
		return out
	}
	return viaJSON(v)
}

// stringify is JSON.stringify for messages: like it, it fails on circular structures.
func stringify(v any) string {
	if isUndefined(v) {
		return "undefined"
	}
	s, ok := jsonv.Stringify(jsonReady(jsonValue(v, map[any]bool{})))
	if !ok {
		return fmt.Sprint(v)
	}
	return s
}

func jsonValue(v any, active map[any]bool) any {
	enter := func(id any) func() {
		if active[id] {
			panic(&TypeError{Message: "Converting circular structure to JSON"})
		}
		active[id] = true
		return func() { delete(active, id) }
	}
	switch x := v.(type) {
	case *Record:
		defer enter(x)()
		return jsonValue(x.value, active)
	case *Relation:
		return jsonValue(x.get(), active)
	case *Object:
		defer enter(x)()
		o := &Object{}
		for _, k := range x.Keys() {
			o.Set(k, jsonValue(x.Value(k), active))
		}
		return o
	case []any:
		if len(x) > 0 {
			defer enter(&x[0])()
		}
		out := newArray(len(x))
		for i, e := range x {
			out[i] = jsonValue(e, active)
		}
		return out
	}
	return v
}

// cloneRecord is cloneWithInternals(record): a structured clone whose root keeps the
// record's primary key and relations; references back to the record lead to the clone.
func cloneRecord(r *Record) *Record {
	clone := &Record{key: r.key, relations: r.relations}
	seen := map[any]any{r: clone}
	switch root := r.value.(type) {
	case *Object:
		o := &Object{}
		clone.value = o
		seen[root] = o
		fillClone(o, root, seen)
	case []any:
		out := newArray(len(root))
		clone.value = out
		for i, e := range root {
			out[i] = cloneWith(e, seen)
		}
	}
	return clone
}

func cloneWith(v any, seen map[any]any) any {
	switch x := v.(type) {
	case *Record:
		if c, ok := seen[x]; ok {
			return c
		}
		switch root := x.value.(type) {
		case *Object:
			o := &Object{}
			seen[x] = o
			fillClone(o, root, seen)
			return o
		case []any:
			out := newArray(len(root))
			seen[x] = out
			for i, e := range root {
				out[i] = cloneWith(e, seen)
			}
			return out
		}
		return cloneWith(x.value, seen)
	case *Relation:
		return cloneWith(x.get(), seen)
	case *Object:
		if c, ok := seen[x]; ok {
			return c
		}
		o := &Object{}
		seen[x] = o
		fillClone(o, x, seen)
		return o
	case []any:
		out := newArray(len(x))
		for i, e := range x {
			out[i] = cloneWith(e, seen)
		}
		return out
	}
	return v
}

func fillClone(dst, src *Object, seen map[any]any) {
	for _, k := range src.Keys() {
		dst.Set(k, cloneWith(src.Value(k), seen))
	}
}

// deepClone is mutative's deepClone: draftable values are copied, reading through getters.
// Relations that lead back to a record being copied recurse forever in JavaScript: that
// fails with a RangeError, as it does there.
func deepClone(v any) any {
	return deepCloneWith(v, map[*Record]bool{})
}

func deepCloneWith(v any, active map[*Record]bool) any {
	switch x := v.(type) {
	case *dnode:
		return deepCloneWith(x.value(), active)
	case *Record:
		if active[x] {
			panic(&RangeError{Message: "Maximum call stack size exceeded"})
		}
		active[x] = true
		defer delete(active, x)
		if arr, ok := x.value.([]any); ok {
			return deepCloneWith(arr, active)
		}
		o := &Object{}
		for _, k := range ownKeys(x) {
			e, _ := prop(x, k)
			o.Set(k, deepCloneWith(e, active))
		}
		return o
	case *Object:
		o := &Object{}
		for _, k := range x.Keys() {
			e, _ := prop(x, k)
			o.Set(k, deepCloneWith(e, active))
		}
		return o
	case []any:
		out := newArray(len(x))
		for i, e := range x {
			out[i] = deepCloneWith(e, active)
		}
		return out
	}
	return v
}

// definePropertyAtPath defines a data value (or a getter, for a *Relation) at path.
func definePropertyAtPath(target any, path []any, value any) {
	if len(path) == 0 {
		panic(invariantf("Failed to define a property at path \"%j\": expected the path to have at least one item", path))
	}
	deep := target
	for _, k := range path[:len(path)-1] {
		next, _ := prop(deep, k)
		if !isObjectLike(next) {
			panic(invariantf("Failed to define property at path \"%j\": part \"%s\" is not an object", path, keyString(k)))
		}
		deep = next
	}
	defineOwn(deep, path[len(path)-1], value)
}

// isObjectLike is typeof v === "object" && v !== null.
func isObjectLike(v any) bool {
	switch v.(type) {
	case *Object, []any, *Record:
		return true
	}
	return false
}

// defineOwn is Object.defineProperty: an existing property keeps its position.
func defineOwn(target any, key pathKey, value any) {
	switch x := target.(type) {
	case *Record:
		if arr, ok := x.value.([]any); ok {
			if i, isIdx := arrayIndex(key); isIdx {
				x.value = setIndex(arr, i, value)
				return
			}
			if x.arrayProps == nil {
				x.arrayProps = &Object{}
			}
			x.arrayProps.Set(keyString(key), value)
			return
		}
		defineOwn(x.value, key, value)
	case *Object:
		x.Set(keyString(key), value)
	case []any:
		if i, ok := arrayIndex(key); ok && i < len(x) {
			x[i] = value
		}
	default:
		panic(&TypeError{Message: "Object.defineProperty called on non-object"})
	}
}

func setIndex(arr []any, i int, v any) []any {
	for len(arr) <= i {
		arr = append(arr, undefined)
	}
	arr[i] = v
	return arr
}

// unsetPath is es-toolkit's unset: deletes the property at path.
func unsetPath(target any, path []any) {
	if len(path) == 0 {
		return
	}
	deep := target
	for _, k := range path[:len(path)-1] {
		next, ok := prop(deep, k)
		if !ok || !isObjectLike(next) {
			return
		}
		deep = next
	}
	key := path[len(path)-1]
	switch x := deep.(type) {
	case *Record:
		if _, ok := x.value.([]any); ok {
			if _, isIdx := arrayIndex(key); !isIdx {
				x.arrayProps.Delete(keyString(key))
				return
			}
		}
		unsetPath(x.value, []any{key})
	case *Object:
		x.Delete(keyString(key))
	case []any:
		if i, ok := arrayIndex(key); ok && i < len(x) {
			x[i] = undefined
		}
	}
}

// TypeError is a JavaScript TypeError.
type TypeError struct{ Message string }

func (e *TypeError) Error() string { return e.Message }

// RangeError is a JavaScript RangeError.
type RangeError struct{ Message string }

func (e *RangeError) Error() string { return e.Message }

// Error is a JavaScript Error thrown by the ported libraries (mutative).
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }
