// Package jsrt holds the JavaScript and lodash behaviour the Postman converter port relies
// on, over jsonv values: errors thrown as panics, JavaScript comparisons and conversions,
// and the lodash helpers openapi-to-postmanv2 calls (get, has, isEmpty, cloneDeep, uniq,
// sortBy and friends).
package jsrt

import (
	"math"
	"sort"
	"strconv"
	"strings"

	"mock/internal/js"
	"mock/internal/jsonv"
)

// Error is a thrown JavaScript error: Name is its constructor, Message its message.
type Error struct {
	Name    string
	Message string
	// Path is json-schema-faker's ParseError path.
	Path    []string
	HasPath bool
}

func (e *Error) Error() string { return e.Message }

// Throw throws a JavaScript error.
func Throw(name, msg string) { panic(&Error{Name: name, Message: msg}) }

// Catch runs f and returns the JavaScript error it throws, if any. Other panics pass.
func Catch(f func()) (err *Error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(*Error); ok {
				err = e
				return
			}
			panic(r)
		}
	}()
	f()
	return nil
}

// Undefined is JavaScript's undefined.
var Undefined any = jsonv.Undefined{}

// IsUndef reports whether v is undefined.
func IsUndef(v any) bool { return jsonv.IsUndefined(v) }

// IsNil is lodash isNil.
func IsNil(v any) bool { return v == nil || jsonv.IsUndefined(v) }

// Obj returns v as an object, if it is one.
func Obj(v any) (*jsonv.Object, bool) {
	o, ok := v.(*jsonv.Object)
	return o, ok && o != nil
}

// Arr returns v as an array, if it is one.
func Arr(v any) ([]any, bool) {
	a, ok := v.([]any)
	return a, ok
}

// IsObject is lodash isObject (objects and arrays; there are no functions here).
func IsObject(v any) bool {
	switch x := v.(type) {
	case *jsonv.Object:
		return x != nil
	case []any:
		return true
	}
	return false
}

// IsPlainObject is lodash isPlainObject.
func IsPlainObject(v any) bool { _, ok := Obj(v); return ok }

// TypeOf is JavaScript's typeof.
func TypeOf(v any) string {
	switch v.(type) {
	case nil, *jsonv.Object, []any:
		return "object"
	case jsonv.Undefined:
		return "undefined"
	case bool:
		return "boolean"
	case float64:
		return "number"
	case string:
		return "string"
	}
	return "object"
}

// Truthy is ToBoolean.
func Truthy(v any) bool { return jsonv.Truthy(v) }

// ToString is String(v).
func ToString(v any) string { return jsonv.ToString(v) }

// ToNumber is Number(v).
func ToNumber(v any) float64 { return jsonv.ToNumber(v) }

// LodashToString is lodash toString: ” for null and undefined, arrays joined with ',',
// -0 kept as '-0'.
func LodashToString(v any) string {
	switch x := v.(type) {
	case nil, jsonv.Undefined:
		return ""
	case string:
		return x
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			if e == nil || jsonv.IsUndefined(e) {
				parts[i] = ""
				continue
			}
			parts[i] = LodashToString(e)
		}
		return strings.Join(parts, ",")
	case float64:
		if x == 0 && math.Signbit(x) {
			return "-0"
		}
	}
	return jsonv.ToString(v)
}

// Keys is Object.keys (array indexes for arrays and strings, nothing for other primitives).
func Keys(v any) []string {
	switch x := v.(type) {
	case *jsonv.Object:
		if x == nil {
			return nil
		}
		return append([]string(nil), x.Keys()...)
	case []any:
		out := make([]string, len(x))
		for i := range x {
			out[i] = strconv.Itoa(i)
		}
		return out
	case string:
		n := len(js.S(x))
		out := make([]string, n)
		for i := 0; i < n; i++ {
			out[i] = strconv.Itoa(i)
		}
		return out
	}
	return nil
}

// Prop is v[k] for an object, array or string, undefined otherwise.
func Prop(v any, k string) any {
	switch x := v.(type) {
	case *jsonv.Object:
		if x == nil {
			return Undefined
		}
		return x.Value(k)
	case []any:
		if k == "length" {
			return float64(len(x))
		}
		if i, err := strconv.Atoi(k); err == nil && i >= 0 && i < len(x) && strconv.Itoa(i) == k {
			return x[i]
		}
	case string:
		u := js.S(x)
		if k == "length" {
			return float64(len(u))
		}
		if i, err := strconv.Atoi(k); err == nil && i >= 0 && i < len(u) && strconv.Itoa(i) == k {
			return u[i : i+1].String()
		}
	}
	return Undefined
}

// HasOwn is Object.prototype.hasOwnProperty.call(v, k).
func HasOwn(v any, k string) bool {
	switch x := v.(type) {
	case *jsonv.Object:
		return x != nil && x.Has(k)
	case []any:
		if k == "length" {
			return true
		}
		i, err := strconv.Atoi(k)
		return err == nil && i >= 0 && i < len(x) && strconv.Itoa(i) == k
	case string:
		if k == "length" {
			return true
		}
		i, err := strconv.Atoi(k)
		return err == nil && i >= 0 && i < len(js.S(x)) && strconv.Itoa(i) == k
	}
	return false
}

// SplitPath is lodash's stringToPath for the simple paths the converter uses
// ("a.b[0].c", "a.0"): dots and brackets separate keys.
func SplitPath(path string) []string {
	var out []string
	var cur strings.Builder
	n := len(path)
	for i := 0; i < n; i++ {
		c := path[i]
		switch c {
		case '.':
			out = append(out, cur.String())
			cur.Reset()
		case '[':
			if cur.Len() > 0 || (i > 0 && path[i-1] != ']' && path[i-1] != '.') {
				out = append(out, cur.String())
				cur.Reset()
			}
			j := strings.IndexByte(path[i:], ']')
			if j < 0 {
				cur.WriteString(path[i:])
				i = n
				continue
			}
			key := path[i+1 : i+j]
			if len(key) >= 2 && (key[0] == '"' || key[0] == '\'') && key[len(key)-1] == key[0] {
				key = key[1 : len(key)-1]
			}
			out = append(out, key)
			i += j
			if i+1 < n && path[i+1] == '.' {
				i++
			}
			continue
		default:
			cur.WriteByte(c)
		}
	}
	if cur.Len() > 0 || len(out) == 0 || (n > 0 && path[n-1] == '.') {
		out = append(out, cur.String())
	}
	return out
}

// GetPath is lodash get(v, keys) with the keys given as an array path.
func GetPath(v any, keys ...string) any {
	cur := v
	for _, k := range keys {
		if IsNil(cur) {
			return Undefined
		}
		cur = Prop(cur, k)
	}
	return cur
}

// Get is lodash get(v, "a.b.c"), undefined when the path is missing.
func Get(v any, path string) any { return GetPath(v, SplitPath(path)...) }

// GetOr is lodash get(v, path, def): def when the result is undefined.
func GetOr(v any, path string, def any) any {
	r := Get(v, path)
	if IsUndef(r) {
		return def
	}
	return r
}

// HasPath is lodash has(v, keys) with an array path.
func HasPath(v any, keys ...string) bool {
	cur := v
	if len(keys) == 0 {
		return false
	}
	for _, k := range keys {
		if IsNil(cur) || !HasOwn(cur, k) {
			return false
		}
		cur = Prop(cur, k)
	}
	return true
}

// Has is lodash has(v, "a.b").
func Has(v any, path string) bool {
	if o, ok := Obj(v); ok && o.Has(path) {
		return true
	}
	return HasPath(v, SplitPath(path)...)
}

// IsEmpty is lodash isEmpty.
func IsEmpty(v any) bool {
	switch x := v.(type) {
	case nil, jsonv.Undefined, bool, float64:
		return true
	case string:
		return x == ""
	case []any:
		return len(x) == 0
	case *jsonv.Object:
		return x == nil || x.Len() == 0
	}
	return true
}

// Size is lodash size.
func Size(v any) int {
	switch x := v.(type) {
	case string:
		return len(js.S(x))
	case []any:
		return len(x)
	case *jsonv.Object:
		if x == nil {
			return 0
		}
		return x.Len()
	}
	return 0
}

// StrictEqual is ===.
func StrictEqual(a, b any) bool {
	switch x := a.(type) {
	case float64:
		y, ok := b.(float64)
		return ok && x == y
	case *jsonv.Object:
		y, ok := b.(*jsonv.Object)
		return ok && x == y
	case []any:
		y, ok := b.([]any)
		return ok && sameSlice(x, y)
	}
	switch b.(type) {
	case *jsonv.Object, []any:
		return false
	}
	return a == b
}

func sameSlice(a, b []any) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 {
		return a == nil && b == nil || (cap(a) == cap(b) && (cap(a) == 0 || &a[:1][0] == &b[:1][0]))
	}
	return &a[0] == &b[0]
}

// SameValueZero is the equality lodash uniq and includes use.
func SameValueZero(a, b any) bool {
	if x, ok := a.(float64); ok {
		if y, ok := b.(float64); ok {
			return x == y || (math.IsNaN(x) && math.IsNaN(y))
		}
		return false
	}
	return StrictEqual(a, b)
}

// IsEqual is lodash isEqual.
func IsEqual(a, b any) bool { return jsonv.Equal(a, b) }

// IndexOf is Array.prototype.indexOf (strict equality).
func IndexOf(list []any, v any) int {
	for i, e := range list {
		if StrictEqual(e, v) {
			return i
		}
	}
	return -1
}

// IncludesString reports whether list holds the string s.
func IncludesString(list []string, s string) bool {
	for _, e := range list {
		if e == s {
			return true
		}
	}
	return false
}

// Uniq is lodash uniq.
func Uniq(list []any) []any {
	out := make([]any, 0, len(list))
	for _, e := range list {
		dup := false
		for _, o := range out {
			if SameValueZero(o, e) {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, e)
		}
	}
	return out
}

// UniqStrings is lodash uniq for strings.
func UniqStrings(list []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(list))
	for _, e := range list {
		if !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	return out
}

// UniqWith is lodash uniqWith.
func UniqWith(list []any, eq func(a, b any) bool) []any {
	out := make([]any, 0, len(list))
	for _, e := range list {
		dup := false
		for _, o := range out {
			if eq(e, o) {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, e)
		}
	}
	return out
}

// toPrimitive is ToPrimitive for the values here: objects become "[object Object]",
// arrays their joined string form.
func toPrimitive(v any) any {
	switch x := v.(type) {
	case *jsonv.Object:
		return "[object Object]"
	case []any:
		return jsonv.ToString(x)
	}
	return v
}

// compareJS is the Abstract Relational Comparison a < b: the result, and false in ok when
// it is undefined (a NaN was involved).
func compareJS(a, b any) (lt bool, ok bool) {
	pa, pb := toPrimitive(a), toPrimitive(b)
	if x, isStr := pa.(string); isStr {
		if y, isStr := pb.(string); isStr {
			return CompareUnits(x, y) < 0, true
		}
	}
	x, y := jsonv.ToNumber(pa), jsonv.ToNumber(pb)
	if math.IsNaN(x) || math.IsNaN(y) {
		return false, false
	}
	return x < y, true
}

// Less is a < b.
func Less(a, b any) bool { lt, ok := compareJS(a, b); return ok && lt }

// Greater is a > b.
func Greater(a, b any) bool { lt, ok := compareJS(b, a); return ok && lt }

// LessEq is a <= b.
func LessEq(a, b any) bool { lt, ok := compareJS(b, a); return ok && !lt }

// GreaterEq is a >= b.
func GreaterEq(a, b any) bool { lt, ok := compareJS(a, b); return ok && !lt }

// CompareUnits compares strings by UTF-16 code units.
func CompareUnits(a, b string) int {
	ua, ub := js.S(a), js.S(b)
	for i := 0; i < len(ua) && i < len(ub); i++ {
		if ua[i] != ub[i] {
			if ua[i] < ub[i] {
				return -1
			}
			return 1
		}
	}
	return len(ua) - len(ub)
}

// compareAscending is lodash's compareAscending (what sortBy uses).
func compareAscending(value, other any) int {
	if StrictEqual(value, other) {
		return 0
	}
	valIsDefined := !IsUndef(value)
	valIsNull := value == nil
	valIsReflexive := !isNaNValue(value)
	othIsDefined := !IsUndef(other)
	othIsNull := other == nil
	othIsReflexive := !isNaNValue(other)
	if (!othIsNull && Greater(value, other)) ||
		(valIsNull && othIsDefined && othIsReflexive) ||
		(!valIsDefined && othIsReflexive) ||
		!valIsReflexive {
		return 1
	}
	if (!valIsNull && Less(value, other)) ||
		(othIsNull && valIsDefined && valIsReflexive) ||
		(!othIsDefined && valIsReflexive) ||
		!othIsReflexive {
		return -1
	}
	return 0
}

func isNaNValue(v any) bool {
	f, ok := v.(float64)
	return ok && math.IsNaN(f)
}

// SortBy is lodash sortBy(list) with the identity iteratee (stable).
func SortBy(list []any) []any {
	out := append([]any(nil), list...)
	sort.SliceStable(out, func(i, j int) bool { return compareAscending(out[i], out[j]) < 0 })
	return out
}

// SortByKey is lodash sortBy(list, iteratee) (stable).
func SortByKey(list []any, key func(any) any) []any {
	out := append([]any(nil), list...)
	keys := make([]any, len(out))
	for i, e := range out {
		keys[i] = key(e)
	}
	idx := make([]int, len(out))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(i, j int) bool { return compareAscending(keys[idx[i]], keys[idx[j]]) < 0 })
	res := make([]any, len(out))
	for i, k := range idx {
		res[i] = out[k]
	}
	return res
}

// CloneDeep is lodash cloneDeep: objects and arrays are copied, sharing and cycles are kept.
func CloneDeep(v any) any { return cloneDeep(v, map[any]any{}) }

func cloneDeep(v any, seen map[any]any) any {
	switch x := v.(type) {
	case *jsonv.Object:
		if x == nil {
			return x
		}
		if c, ok := seen[x]; ok {
			return c
		}
		c := jsonv.NewObject()
		seen[x] = c
		for _, k := range x.Keys() {
			c.Set(k, cloneDeep(x.Value(k), seen))
		}
		return c
	case []any:
		if len(x) > 0 {
			if c, ok := seen[&x[0]]; ok {
				return c
			}
		}
		c := make([]any, len(x))
		if len(x) > 0 {
			seen[&x[0]] = c
		}
		for i, e := range x {
			c[i] = cloneDeep(e, seen)
		}
		return c
	}
	return v
}

// Clone is lodash clone (shallow).
func Clone(v any) any {
	switch x := v.(type) {
	case *jsonv.Object:
		if x == nil {
			return x
		}
		return x.Clone()
	case []any:
		return append([]any{}, x...)
	}
	return v
}

// UTF16Len is a string's length in UTF-16 code units.
func UTF16Len(s string) int { return len(js.S(s)) }

// Substr is String.prototype.substr(start, length) for start >= 0.
func Substr(s string, start, length int) string {
	u := js.S(s)
	if start > len(u) {
		start = len(u)
	}
	end := start + length
	if length < 0 {
		end = start
	}
	if end > len(u) {
		end = len(u)
	}
	return u[start:end].String()
}

// Substring is String.prototype.substring(start, end) for in-range integers.
func Substring(s string, start, end int) string {
	u := js.S(s)
	if start > len(u) {
		start = len(u)
	}
	if end > len(u) {
		end = len(u)
	}
	if start > end {
		start, end = end, start
	}
	return u[start:end].String()
}

// Round is Math.round.
func Round(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	f := math.Floor(x)
	if x-f >= 0.5 {
		return f + 1
	}
	if f == 0 && math.Signbit(x) {
		return math.Copysign(0, -1)
	}
	return f
}

// ParseInt is parseInt(String(v), 10).
func ParseInt(v any) float64 {
	s := strings.TrimLeftFunc(jsonv.ToString(v), IsSpace)
	sign := 1.0
	if strings.HasPrefix(s, "-") {
		sign = -1
		s = s[1:]
	} else if strings.HasPrefix(s, "+") {
		s = s[1:]
	}
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return math.NaN()
	}
	f, _ := strconv.ParseFloat(s[:i], 64)
	return sign * f
}

// ParseFloat is parseFloat(String(v)).
func ParseFloat(v any) float64 {
	if f, ok := v.(float64); ok {
		return f
	}
	s := strings.TrimLeftFunc(jsonv.ToString(v), IsSpace)
	for _, p := range []string{"Infinity", "+Infinity", "-Infinity"} {
		if strings.HasPrefix(s, p) {
			if p[0] == '-' {
				return math.Inf(-1)
			}
			return math.Inf(1)
		}
	}
	// the longest prefix that is a StrDecimalLiteral
	i := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	digits := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		digits++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			digits++
		}
	}
	if digits == 0 {
		return math.NaN()
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		k := j
		for k < len(s) && s[k] >= '0' && s[k] <= '9' {
			k++
		}
		if k > j {
			i = k
		}
	}
	f, err := strconv.ParseFloat(strings.TrimSuffix(s[:i], "."), 64)
	if err != nil {
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return f
		}
		return math.NaN()
	}
	return f
}

// ToLower is lodash toLower (String.prototype.toLowerCase on the string form).
func ToLower(v any) string { return js.ToLower(LodashToString(v)) }

// Concat is Array.prototype.concat for arrays of values.
func Concat(lists ...[]any) []any {
	var out []any
	for _, l := range lists {
		out = append(out, l...)
	}
	if out == nil {
		out = []any{}
	}
	return out
}

// IsSafeInteger is Number.isSafeInteger.
func IsSafeInteger(v any) bool {
	f, ok := v.(float64)
	return ok && f == math.Trunc(f) && math.Abs(f) <= 9007199254740991
}

// ToSafeInteger is lodash toSafeInteger.
func ToSafeInteger(v any) float64 {
	f := jsonv.ToNumber(v)
	if s, ok := v.(string); ok {
		f = lodashToNumber(s)
	}
	if math.IsNaN(f) {
		return 0
	}
	if math.IsInf(f, 0) {
		if f > 0 {
			f = math.MaxFloat64
		} else {
			f = -math.MaxFloat64
		}
	}
	f = math.Trunc(f)
	if f > 9007199254740991 {
		return 9007199254740991
	}
	if f < -9007199254740991 {
		return -9007199254740991
	}
	return f + 0
}

func lodashToNumber(s string) float64 {
	t := strings.TrimSpace(s)
	if len(t) > 2 && t[0] == '0' && (t[1] == 'b' || t[1] == 'B' || t[1] == 'o' || t[1] == 'O') {
		base := 2
		if t[1] == 'o' || t[1] == 'O' {
			base = 8
		}
		n, err := strconv.ParseInt(t[2:], base, 64)
		if err != nil {
			return math.NaN()
		}
		return float64(n)
	}
	return jsonv.StringToNumber(s)
}

// IsSpace reports whether r is JavaScript white space or a line terminator.
func IsSpace(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\v', '\f', '\r', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}
