// Package jsonv holds JSON values the way JavaScript holds them: numbers are float64,
// objects keep JavaScript's property order (array-index keys first, ascending, then the
// other keys in insertion order), and undefined is a value of its own.
//
// A value is one of: nil (null), Undefined, bool, float64, string, []any or *Object.
package jsonv

import (
	"math"
	"sort"
	"strconv"
	"strings"
)

// Undefined is JavaScript's undefined. JSON serialization skips it in objects and writes
// null for it in arrays.
type Undefined struct{}

// Object is a JavaScript plain object. The zero value is empty and ready to use.
// Objects are compared by pointer where identity matters (as JavaScript does).
type Object struct {
	keys   []string
	values map[string]any
}

// NewObject returns an empty object.
func NewObject() *Object { return &Object{} }

// isIndex reports whether k is an array index: the canonical form of an integer in
// [0, 2^32-2]. JavaScript orders such keys first, ascending.
func isIndex(k string) (uint64, bool) {
	if k == "" || len(k) > 10 || (len(k) > 1 && k[0] == '0') {
		return 0, false
	}
	n, err := strconv.ParseUint(k, 10, 64)
	if err != nil || n > math.MaxUint32-1 {
		return 0, false
	}
	return n, true
}

// Len is the number of properties.
func (o *Object) Len() int {
	if o == nil {
		return 0
	}
	return len(o.keys)
}

// Keys is Object.keys: the property names in JavaScript order. The slice is shared.
func (o *Object) Keys() []string {
	if o == nil {
		return nil
	}
	return o.keys
}

// Has is the in operator for own properties.
func (o *Object) Has(k string) bool {
	if o == nil {
		return false
	}
	_, ok := o.values[k]
	return ok
}

// Get returns the property value, or Undefined{} and false when it is missing.
func (o *Object) Get(k string) (any, bool) {
	if o == nil {
		return Undefined{}, false
	}
	v, ok := o.values[k]
	if !ok {
		return Undefined{}, false
	}
	return v, true
}

// Value returns the property value, Undefined{} when it is missing.
func (o *Object) Value(k string) any {
	v, _ := o.Get(k)
	return v
}

// Set assigns a property, keeping JavaScript's key order.
func (o *Object) Set(k string, v any) {
	if o.values == nil {
		o.values = map[string]any{}
	}
	if _, ok := o.values[k]; ok {
		o.values[k] = v
		return
	}
	o.values[k] = v
	if n, ok := isIndex(k); ok {
		// Insert among the leading index keys.
		i := sort.Search(len(o.keys), func(i int) bool {
			m, isIdx := isIndex(o.keys[i])
			return !isIdx || m > n
		})
		o.keys = append(o.keys, "")
		copy(o.keys[i+1:], o.keys[i:])
		o.keys[i] = k
		return
	}
	o.keys = append(o.keys, k)
}

// Delete removes a property.
func (o *Object) Delete(k string) {
	if o == nil {
		return
	}
	if _, ok := o.values[k]; !ok {
		return
	}
	delete(o.values, k)
	for i, key := range o.keys {
		if key == k {
			o.keys = append(o.keys[:i:i], o.keys[i+1:]...)
			break
		}
	}
}

// Clone is the spread {...o}: a shallow copy.
func (o *Object) Clone() *Object {
	c := &Object{}
	if o == nil {
		return c
	}
	c.keys = append([]string(nil), o.keys...)
	c.values = make(map[string]any, len(o.values))
	for k, v := range o.values {
		c.values[k] = v
	}
	return c
}

// Assign is Object.assign(o, src): copies src's properties in src's order.
func (o *Object) Assign(src *Object) *Object {
	for _, k := range src.Keys() {
		o.Set(k, src.values[k])
	}
	return o
}

// Entries returns the properties as pairs, in order.
func (o *Object) Entries() []Pair {
	out := make([]Pair, 0, o.Len())
	for _, k := range o.Keys() {
		out = append(out, Pair{k, o.values[k]})
	}
	return out
}

// Pair is one property.
type Pair struct {
	Key   string
	Value any
}

// FromPairs builds an object from pairs (later pairs overwrite earlier ones).
func FromPairs(pairs ...Pair) *Object {
	o := &Object{}
	for _, p := range pairs {
		o.Set(p.Key, p.Value)
	}
	return o
}

// DeepCopy copies objects and arrays recursively.
func DeepCopy(v any) any {
	switch x := v.(type) {
	case *Object:
		c := &Object{keys: append([]string(nil), x.keys...), values: make(map[string]any, len(x.values))}
		for k, e := range x.values {
			c.values[k] = DeepCopy(e)
		}
		return c
	case []any:
		c := make([]any, len(x))
		for i, e := range x {
			c[i] = DeepCopy(e)
		}
		return c
	}
	return v
}

// Equal is deep equality (lodash isEqual for JSON values).
func Equal(a, b any) bool {
	switch x := a.(type) {
	case *Object:
		y, ok := b.(*Object)
		if !ok || x.Len() != y.Len() {
			return false
		}
		for _, k := range x.keys {
			yv, ok := y.values[k]
			if !ok || !Equal(x.values[k], yv) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !Equal(x[i], y[i]) {
				return false
			}
		}
		return true
	case float64:
		y, ok := b.(float64)
		return ok && (x == y || (math.IsNaN(x) && math.IsNaN(y)))
	}
	return a == b
}

// TypeOf is JavaScript's typeof, with "null" and "array" told apart.
func TypeOf(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case Undefined:
		return "undefined"
	case bool:
		return "boolean"
	case float64:
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	case *Object:
		return "object"
	}
	return "unknown"
}

// IsObject is lodash isPlainObject for this value model.
func IsObject(v any) bool {
	_, ok := v.(*Object)
	return ok
}

// Truthy is JavaScript's ToBoolean.
func Truthy(v any) bool {
	switch x := v.(type) {
	case nil, Undefined:
		return false
	case bool:
		return x
	case float64:
		return x != 0 && !math.IsNaN(x)
	case string:
		return x != ""
	}
	return true
}

// IsUndefined reports whether v is undefined.
func IsUndefined(v any) bool {
	_, ok := v.(Undefined)
	return ok
}

// Nullish reports whether v is null or undefined.
func Nullish(v any) bool {
	return v == nil || IsUndefined(v)
}

// NumberString is Number.prototype.toString() (radix 10).
func NumberString(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	case f == 0:
		return "0"
	case f < 0:
		return "-" + NumberString(-f)
	}
	s := strconv.FormatFloat(f, 'e', -1, 64)
	mant, exp, _ := strings.Cut(s, "e")
	digits := strings.Replace(mant, ".", "", 1)
	e, _ := strconv.Atoi(exp)
	n := e + 1
	k := len(digits)
	switch {
	case k <= n && n <= 21:
		return digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		return digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		return "0." + strings.Repeat("0", -n) + digits
	}
	sign := "+"
	if n-1 < 0 {
		sign = "-"
	}
	expAbs := n - 1
	if expAbs < 0 {
		expAbs = -expAbs
	}
	if k == 1 {
		return digits + "e" + sign + strconv.Itoa(expAbs)
	}
	return digits[:1] + "." + digits[1:] + "e" + sign + strconv.Itoa(expAbs)
}

// ToString is JavaScript's String(v).
func ToString(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case Undefined:
		return "undefined"
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return NumberString(x)
	case string:
		return x
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			if !Nullish(e) {
				parts[i] = ToString(e)
			}
		}
		return strings.Join(parts, ",")
	case *Object:
		return "[object Object]"
	}
	return ""
}

// ToNumber is JavaScript's Number(v) for primitives (objects give NaN, arrays follow
// their string form).
func ToNumber(v any) float64 {
	switch x := v.(type) {
	case nil:
		return 0
	case bool:
		if x {
			return 1
		}
		return 0
	case float64:
		return x
	case string:
		return StringToNumber(x)
	case []any:
		return StringToNumber(ToString(x))
	}
	return math.NaN()
}

// StringToNumber is Number(s) for a string.
func StringToNumber(s string) float64 {
	t := strings.TrimFunc(s, isJSSpace)
	if t == "" {
		return 0
	}
	switch t {
	case "Infinity", "+Infinity":
		return math.Inf(1)
	case "-Infinity":
		return math.Inf(-1)
	}
	if len(t) > 2 && t[0] == '0' {
		base := 0
		switch t[1] {
		case 'x', 'X':
			base = 16
		case 'o', 'O':
			base = 8
		case 'b', 'B':
			base = 2
		}
		if base != 0 {
			n, err := strconv.ParseUint(t[2:], base, 64)
			if err != nil {
				return math.NaN()
			}
			return float64(n)
		}
	}
	for _, c := range t {
		if !(c >= '0' && c <= '9' || c == '.' || c == 'e' || c == 'E' || c == '+' || c == '-') {
			return math.NaN()
		}
	}
	f, err := strconv.ParseFloat(t, 64)
	if err != nil {
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return f
		}
		return math.NaN()
	}
	return f
}

func isJSSpace(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\v', '\f', '\r', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}
