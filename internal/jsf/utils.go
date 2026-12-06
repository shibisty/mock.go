package jsf

// core/utils.mjs

import (
	"math"
	"reflect"
	"strconv"
	"strings"

	"mock/internal/ajv"
	"mock/internal/js"
	"mock/internal/jsonv"
)

func asObject(v any) (*jsonv.Object, bool) {
	o, ok := v.(*jsonv.Object)
	return o, ok && o != nil
}

// get is v[key] for any value: properties of objects, indices and "length" of arrays,
// undefined for primitives (reading a property of null or undefined throws).
func get(v any, key string) any {
	switch x := v.(type) {
	case *jsonv.Object:
		return x.Value(key)
	case []any:
		if key == "length" {
			return float64(len(x))
		}
		if i, err := strconv.Atoi(key); err == nil && i >= 0 && i < len(x) && strconv.Itoa(i) == key {
			return x[i]
		}
		return jsonv.Undefined{}
	case string:
		u := js.S(x)
		if key == "length" {
			return float64(len(u))
		}
		if i, err := strconv.Atoi(key); err == nil && i >= 0 && i < len(u) && strconv.Itoa(i) == key {
			return u[i : i+1].String()
		}
		return jsonv.Undefined{}
	case nil, jsonv.Undefined:
		throwJS("TypeError", "Cannot read properties of "+jsonv.ToString(v)+" (reading '"+key+"')")
	}
	return jsonv.Undefined{}
}

// keys is Object.keys for objects and arrays.
func keys(v any) []string {
	switch x := v.(type) {
	case *jsonv.Object:
		return append([]string(nil), x.Keys()...)
	case []any:
		out := make([]string, len(x))
		for i := range x {
			out[i] = strconv.Itoa(i)
		}
		return out
	case string:
		u := js.S(x)
		out := make([]string, len(u))
		for i := range u {
			out[i] = strconv.Itoa(i)
		}
		return out
	case nil, jsonv.Undefined:
		throwJS("TypeError", "Cannot convert undefined or null to object")
	}
	return nil
}

// isArray is Array.isArray.
func isArray(v any) bool {
	_, ok := v.([]any)
	return ok
}

// typeofObject is typeof v === 'object' (null included).
func typeofObject(v any) bool {
	switch v.(type) {
	case nil, *jsonv.Object, []any:
		return true
	}
	return false
}

// strictEqual is ===.
func strictEqual(a, b any) bool {
	switch x := a.(type) {
	case *jsonv.Object:
		y, ok := b.(*jsonv.Object)
		return ok && x == y
	case []any:
		y, ok := b.([]any)
		return ok && len(x) == len(y) && reflect.ValueOf(x).Pointer() == reflect.ValueOf(y).Pointer()
	case float64:
		y, ok := b.(float64)
		return ok && x == y
	case thunkFn:
		return false
	}
	return a == b
}

// sameValueZero is Array.prototype.includes' comparison.
func sameValueZero(a, b any) bool {
	if x, ok := a.(float64); ok {
		if y, ok := b.(float64); ok && math.IsNaN(x) && math.IsNaN(y) {
			return true
		}
	}
	return strictEqual(a, b)
}

func indexOf(list []any, v any) int {
	for i, x := range list {
		if strictEqual(x, v) {
			return i
		}
	}
	return -1
}

func includesString(list []any, s string) bool {
	for _, x := range list {
		if y, ok := x.(string); ok && y == s {
			return true
		}
	}
	return false
}

// less is the abstract relational comparison a < b.
func less(a, b any) bool {
	if x, ok := a.(string); ok {
		if y, ok := b.(string); ok {
			return compareUnits(x, y) < 0
		}
	}
	x, y := toPrimitiveNumber(a), toPrimitiveNumber(b)
	return x < y
}

func compareUnits(a, b string) int {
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

func toPrimitiveNumber(v any) float64 {
	if _, ok := v.(*jsonv.Object); ok {
		return math.NaN()
	}
	return num(v)
}

// lessEq is a <= b.
func lessEq(a, b any) bool {
	if x, ok := a.(string); ok {
		if y, ok := b.(string); ok {
			return compareUnits(x, y) <= 0
		}
	}
	x, y := toPrimitiveNumber(a), toPrimitiveNumber(b)
	return x <= y
}

// jsRound is Math.round.
func jsRound(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	f := math.Floor(x)
	if x-f >= 0.5 {
		return f + 1
	}
	return f
}

// sliceIndex resolves a slice() bound.
func sliceIndex(v float64, n int) int {
	if math.IsNaN(v) {
		return 0
	}
	v = math.Trunc(v)
	if v < 0 {
		v += float64(n)
		if v < 0 {
			return 0
		}
	}
	if v > float64(n) {
		return n
	}
	return int(v)
}

// jsSlice is Array.prototype.slice(0, end).
func jsSlice[T any](list []T, end float64) []T {
	return append([]T(nil), list[:sliceIndex(end, len(list))]...)
}

const maxSafeInteger = 9007199254740991.0

// isNumeric matches /^(0|[1-9][0-9]*)$/.
func isNumeric(v any) bool {
	s, ok := v.(string)
	if !ok || s == "" {
		return false
	}
	if s == "0" {
		return true
	}
	if s[0] < '1' || s[0] > '9' {
		return false
	}
	for i := 1; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func hasProperties(o *jsonv.Object, props ...string) bool {
	for _, p := range props {
		if !isUndef(o.Value(p)) {
			return true
		}
	}
	return false
}

// padTwo is `0${n}`.slice(-2).
func padTwo(v float64) string {
	s := "0" + jsonv.NumberString(v)
	u := js.S(s)
	if len(u) > 2 {
		u = u[len(u)-2:]
	}
	return u.String()
}

func jsMax(a, b float64) float64 {
	if math.IsNaN(a) || math.IsNaN(b) {
		return math.NaN()
	}
	return math.Max(a, b)
}

func jsMin(a, b float64) float64 {
	if math.IsNaN(a) || math.IsNaN(b) {
		return math.NaN()
	}
	return math.Min(a, b)
}

func clampDate(value string) string {
	if strings.Contains(value, " ") {
		return substr(parseDate(value).toISOString(), 0, 10)
	}
	parts := strings.Split(strings.Split(value, "T")[0], "-")
	for len(parts) < 3 {
		parts = append(parts, "undefined")
	}
	year := parts[0]
	month := padTwo(jsMax(1, jsMin(12, jsonv.StringToNumber(parts[1]))))
	day := padTwo(jsMax(1, jsMin(31, jsonv.StringToNumber(parts[2]))))
	return year + "-" + month + "-" + day
}

func clampDateTime(value string) string {
	if strings.Contains(value, " ") {
		return substr(parseDate(value).toISOString(), 0, 10)
	}
	datePart, timePart, ok := strings.Cut(value, "T")
	if !ok {
		throwJS("TypeError", "Cannot read properties of undefined (reading 'substr')")
	}
	if i := strings.IndexByte(timePart, 'T'); i >= 0 {
		timePart = timePart[:i]
	}
	d := strings.Split(datePart, "-")
	for len(d) < 3 {
		d = append(d, "undefined")
	}
	t := strings.Split(substr(timePart, 0, 8), ":")
	for len(t) < 3 {
		t = append(t, "undefined")
	}
	clamp := func(s string, lo, hi float64) string {
		return padTwo(jsMax(lo, jsMin(hi, jsonv.StringToNumber(s))))
	}
	return d[0] + "-" + clamp(d[1], 1, 12) + "-" + clamp(d[2], 1, 31) + "T" +
		clamp(t[0], 1, 23) + ":" + clamp(t[1], 1, 59) + ":" + clamp(t[2], 1, 59) + ".000Z"
}

// trimMillisZeros is .replace(/([0-9])0+Z$/, '$1Z'): the leftmost match starts at the
// digit before the run of zeros, or at the run's first zero.
func trimMillisZeros(s string) string {
	if !strings.HasSuffix(s, "Z") {
		return s
	}
	body := s[:len(s)-1]
	start := len(body)
	for start > 0 && body[start-1] == '0' {
		start--
	}
	zeros := len(body) - start
	switch {
	case zeros >= 1 && start > 0 && body[start-1] >= '1' && body[start-1] <= '9':
		return body[:start] + "Z"
	case zeros >= 2:
		return body[:start+1] + "Z"
	}
	return s
}

// testPattern is new RegExp(pattern).test(value); patterns Go cannot express pass.
func testPattern(pattern, value string) bool {
	re := ajv.CompileJS(pattern)
	if re == nil {
		return true
	}
	return re.MatchString(value)
}

// typecast is utils.typecast: it runs the generator with the schema's length and range
// limits and casts the result to the schema's type.
func (c *ctx) typecast(typ any, schema *jsonv.Object, callback func(params map[string]float64) any) any {
	g := c.g
	params := map[string]float64{}
	t := typ
	if !jsonv.Truthy(t) {
		t = schema.Value("type")
	}
	switch t {
	case "integer", "number":
		hasMin, hasMax := !isUndef(schema.Value("minimum")), !isUndef(schema.Value("maximum"))
		if hasMin {
			params["minimum"] = num(schema.Value("minimum"))
		}
		if hasMax {
			params["maximum"] = num(schema.Value("maximum"))
		}
		if enum, ok := schema.Value("enum").([]any); ok && jsonv.Truthy(enum) {
			lo, hi := 0.0, math.Inf(1)
			if hasMin {
				lo = truthyOr(params["minimum"], 0)
			}
			if hasMax {
				hi = truthyOr(params["maximum"], math.Inf(1))
			}
			lo, hi = jsMax(lo, 0), jsMin(hi, math.Inf(1))
			step := 1.0
			if m := schema.Value("multipleOf"); jsonv.Truthy(m) {
				step = num(m)
			}
			if jsonv.Truthy(schema.Value("exclusiveMinimum")) && lo == num(schema.Value("minimum")) {
				lo += step
			}
			if jsonv.Truthy(schema.Value("exclusiveMaximum")) && hi == num(schema.Value("maximum")) {
				hi -= step
			}
			if (lo != 0 && !math.IsNaN(lo)) || hi != math.Inf(1) {
				var kept []any
				for _, x := range enum {
					if lessEq(lo, x) && lessEq(x, hi) {
						kept = append(kept, x)
					}
				}
				if kept == nil {
					kept = []any{}
				}
				schema.Set("enum", kept)
			}
		}
	case "string":
		params["minLength"] = orNumber(g.opt("minLength"), 0)
		params["maxLength"] = orNumber(g.opt("maxLength"), maxSafeInteger)
		if v := schema.Value("minLength"); !isUndef(v) {
			params["minLength"] = jsMax(params["minLength"], num(v))
		}
		if v := schema.Value("maxLength"); !isUndef(v) {
			params["maxLength"] = jsMin(params["maxLength"], num(v))
		}
	}

	value := callback(params)
	if jsonv.Nullish(value) {
		return nil
	}
	switch t {
	case "number":
		if isNumeric(value) {
			value = parseFloatJS(value.(string))
		}
	case "integer":
		if isNumeric(value) {
			value = parseFloatJS(value.(string))
		}
	case "boolean":
		value = jsonv.Truthy(value)
	case "string":
		switch value.(type) {
		case float64, bool:
			return value
		}
		s := jsonv.ToString(value)
		lo := jsMax(truthyOr(params["minLength"], 0), 0)
		hi := jsMin(truthyOr(params["maxLength"], math.Inf(1)), math.Inf(1))
		hasPattern := jsonv.Truthy(schema.Value("pattern"))
		prev := ""
		noChange := 0
		for float64(jsLen(s)) < lo {
			prev = s
			if !hasPattern {
				fill := []any{" ", "/", "_", "-", "+", "=", "@", "^"}
				s += jsonv.ToString(g.pickValue(fill)) + s
			} else {
				s += g.randexp(jsonv.ToString(schema.Value("pattern")))
			}
			if s == prev {
				noChange++
				if noChange == 3 {
					break
				}
			} else {
				noChange = 0
			}
		}
		if float64(jsLen(s)) > hi {
			s = substr(s, 0, int(hi))
			if hasPattern {
				p := jsonv.ToString(schema.Value("pattern"))
				if !testPattern(p, s) {
					temp := s
					minLength := jsMax(float64(jsLen(s))-num(g.opt("maxRegexRetry")), lo)
					for float64(jsLen(temp)) > minLength && !testPattern(p, temp) {
						u := js.S(temp)
						temp = u[:len(u)-1].String()
						if testPattern(p, temp) {
							s = temp
						}
					}
				}
			}
		}
		switch schema.Value("format") {
		case "date-time", "datetime":
			s = trimMillisZeros(parseDate(clampDateTime(s)).toISOString())
		case "full-date", "date":
			s = substr(parseDate(clampDate(s)).toISOString(), 0, 10)
		case "time":
			s = substr(parseDate("1969-01-01 "+s).toISOString(), 11, 1<<30)
		}
		return s
	}
	return value
}

func truthyOr(v, def float64) float64 {
	if v == 0 || math.IsNaN(v) {
		return def
	}
	return v
}

// merge is utils.merge(a, b): b's properties into a, recursively.
func merge(a, b any) any {
	ao, aIsObj := a.(*jsonv.Object)
	if !aIsObj {
		switch a.(type) {
		case nil, jsonv.Undefined:
			throwJS("TypeError", "Cannot convert undefined or null to object")
		case []any:
			// Arrays take numeric properties; json-schema-faker never merges into one.
			return a
		}
		if len(keys(b)) > 0 {
			throwJS("TypeError", "Cannot create property '"+keys(b)[0]+"' on "+typeofJS(a)+" '"+jsonv.ToString(a)+"'")
		}
		return a
	}
	for _, key := range keys(b) {
		bv := get(b, key)
		switch {
		case !typeofObject(bv) || bv == nil:
			ao.Set(key, bv)
		case isArray(bv):
			cur := ao.Value(key)
			if !jsonv.Truthy(cur) {
				cur = []any{}
			}
			arr, curIsArray := cur.([]any)
			for i, value := range bv.([]any) {
				if ao.Value("type") == "array" && get(b, "type") == "array" {
					if !curIsArray {
						continue
					}
					var target any = jsonv.NewObject()
					if i < len(arr) && jsonv.Truthy(arr[i]) {
						target = arr[i]
					}
					merged := merge(target, value)
					for len(arr) <= i {
						arr = append(arr, jsonv.Undefined{})
					}
					arr[i] = merged
				} else if curIsArray && indexOf(arr, value) == -1 {
					arr = append(arr, value)
				}
			}
			if curIsArray {
				ao.Set(key, arr)
			} else {
				ao.Set(key, cur)
			}
		default:
			cur := ao.Value(key)
			if co, ok := cur.(*jsonv.Object); ok {
				ao.Set(key, merge(co, bv))
			} else {
				ao.Set(key, merge(jsonv.NewObject(), bv))
			}
		}
	}
	return ao
}

// clone is utils.clone: a deep copy that keeps shared and circular references.
func clone(v any) any {
	cache := map[any]any{}
	var rec func(v any) any
	rec = func(v any) any {
		switch x := v.(type) {
		case *jsonv.Object:
			if x == nil {
				return x
			}
			if c, ok := cache[x]; ok {
				return c
			}
			out := jsonv.NewObject()
			cache[x] = out
			for _, k := range x.Keys() {
				out.Set(k, rec(x.Value(k)))
			}
			return out
		case []any:
			if len(x) == 0 {
				return []any{}
			}
			key := &x[0]
			if c, ok := cache[key]; ok {
				return c
			}
			out := make([]any, len(x))
			cache[key] = out
			for i, e := range x {
				out[i] = rec(e)
			}
			return out
		}
		return v
	}
	return rec(v)
}

// short is utils.short: the value as indented JSON, cut at 400 characters.
func short(v any) string {
	s, _ := jsonv.Stringify(v)
	l, ok := jsonv.StringifyIndent(v, "  ")
	if !ok {
		l = "undefined"
	}
	if jsLen(s) > 400 {
		return substr(l, 0, 400) + "..."
	}
	return l
}

// anyValue is utils.anyValue. The array literal calls Math.random twice before the pick.
func (g *Generator) anyValue() any {
	r1 := g.mathRandom()
	r2 := g.mathRandom()
	values := []any{false, true, nil, -1.0, math.NaN(), math.Pi, math.Inf(1), jsonv.Undefined{}, []any{}, jsonv.NewObject(), r1, substrFrom(radix36(r2), 2)}
	return g.pickValue(values)
}

func substrFrom(s string, start int) string {
	if start >= len(s) {
		return ""
	}
	return s[start:]
}

// radix36 is Number.prototype.toString(36) for a value in [0, 1) (V8's
// DoubleToRadixCString).
func radix36(value float64) string {
	const chars = "0123456789abcdefghijklmnopqrstuvwxyz"
	const radix = 36
	integer := math.Floor(value)
	fraction := value - integer
	delta := 0.5 * (math.Nextafter(value, math.Inf(1)) - value)
	delta = math.Max(math.Nextafter(0, 1), delta)
	var buf []byte
	if fraction >= delta {
		buf = append(buf, '.')
		for {
			// float64(...) rounds each product, so arm64 cannot fuse it into an FMA (V8 does not).
			fraction = float64(fraction * radix)
			delta = float64(delta * radix)
			digit := int(fraction)
			buf = append(buf, chars[digit])
			fraction -= float64(digit)
			if fraction > 0.5 || (fraction == 0.5 && digit&1 == 1) {
				if fraction+delta > 1 {
					for {
						last := buf[len(buf)-1]
						buf = buf[:len(buf)-1]
						if len(buf) == 0 {
							integer++
							break
						}
						if d := byteDigit(last); d+1 < radix {
							buf = append(buf, chars[d+1])
							break
						}
					}
					break
				}
			}
			if !(fraction >= delta) {
				break
			}
		}
	}
	return strconv.FormatFloat(integer, 'f', 0, 64) + string(buf)
}

func byteDigit(c byte) int {
	if c > '9' {
		return int(c-'a') + 10
	}
	return int(c - '0')
}

func hasValue(schema any, value any) bool {
	enum := get(schema, "enum")
	if jsonv.Truthy(enum) {
		if list, ok := enum.([]any); ok {
			for _, x := range list {
				if sameValueZero(x, value) {
					return true
				}
			}
		}
		return false
	}
	if c := get(schema, "const"); jsonv.Truthy(c) {
		return strictEqual(c, value)
	}
	return false
}

// notValue is utils.notValue: a schema for values the "not" schema rejects.
func (g *Generator) notValue(schema, parent *jsonv.Object) *jsonv.Object {
	cp := merge(jsonv.NewObject(), parent).(*jsonv.Object)
	if v := schema.Value("minimum"); !isUndef(v) {
		cp.Set("maximum", v)
		cp.Set("exclusiveMaximum", true)
	}
	if v := schema.Value("maximum"); !isUndef(v) {
		if less(cp.Value("maximum"), v) {
			cp.Set("minimum", 0.0)
		} else {
			cp.Set("minimum", v)
		}
		cp.Set("exclusiveMinimum", true)
	}
	if v := schema.Value("minLength"); !isUndef(v) {
		cp.Set("maxLength", v)
	}
	if v := schema.Value("maxLength"); !isUndef(v) {
		if less(cp.Value("maxLength"), v) {
			cp.Set("minLength", 0.0)
		} else {
			cp.Set("minLength", v)
		}
	}
	if t := schema.Value("type"); jsonv.Truthy(t) {
		types := []any{t}
		if list, ok := t.([]any); ok {
			types = list
		}
		var candidates []any
		for _, x := range []string{"integer", "number", "string", "boolean", "null"} {
			ok := true
			for _, typ := range types {
				if x == "number" || x == "integer" {
					if typ == "number" || typ == "integer" {
						ok = false
					}
				} else if typ == x {
					ok = false
				}
			}
			if ok {
				candidates = append(candidates, x)
			}
		}
		cp.Set("type", g.pickValue(candidates))
	} else if enum, ok := schema.Value("enum").([]any); ok {
		var value any
		for {
			value = g.anyValue()
			if indexOf(enum, value) == -1 {
				break
			}
		}
		cp.Set("enum", []any{value})
	} else if jsonv.Truthy(schema.Value("enum")) {
		throwJS("TypeError", "schema.enum.indexOf is not a function")
	}
	if req, ok := schema.Value("required").([]any); ok && jsonv.Truthy(cp.Value("properties")) {
		if props, ok := cp.Value("properties").(*jsonv.Object); ok {
			for _, r := range req {
				props.Delete(jsonv.ToString(r))
			}
		}
	}
	return cp
}

func validateValueForSchema(value any, schema any) bool {
	min, max := get(schema, "minimum"), get(schema, "maximum")
	hasMin, hasMax := !isUndef(min), !isUndef(max)
	return (hasMin || hasMax) && (!hasMin || lessEq(min, value)) && (!hasMax || lessEq(value, max))
}

// validate is utils.validate: whether some schema rejects the value.
func validate(value any, schemas []any) bool {
	for _, s := range schemas {
		if !validateValueForSchema(value, s) {
			return true
		}
	}
	return false
}

func isKey(prop string) bool {
	switch prop {
	case "enum", "const", "default", "examples", "required", "definitions", "items", "properties":
		return true
	}
	return false
}

// omitProps is utils.omitProps.
func omitProps(obj *jsonv.Object, props ...string) *jsonv.Object {
	out := jsonv.NewObject()
	for _, k := range obj.Keys() {
		skip := false
		for _, p := range props {
			if p == k {
				skip = true
			}
		}
		if skip {
			continue
		}
		v := obj.Value(k)
		switch x := v.(type) {
		case []any:
			out.Set(k, append([]any{}, x...))
		case *jsonv.Object:
			out.Set(k, merge(jsonv.NewObject(), x))
		case thunkFn:
			out.Set(k, jsonv.NewObject())
		default:
			out.Set(k, v)
		}
	}
	return out
}

// template is utils.template: #{name} replaced by the root schema's value.
func template(value any, schema any) any {
	switch x := value.(type) {
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = template(e, schema)
		}
		return out
	case string:
		var b strings.Builder
		for i := 0; i < len(x); {
			if strings.HasPrefix(x[i:], "#{") {
				j := i + 2
				for j < len(x) && (isWordByte(x[j]) || x[j] == '.' || x[j] == '-') {
					j++
				}
				if j > i+2 && j < len(x) && x[j] == '}' {
					b.WriteString(jsonv.ToString(get(schema, x[i+2:j])))
					i = j + 1
					continue
				}
			}
			b.WriteByte(x[i])
			i++
		}
		return b.String()
	}
	return value
}

func isWordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

func isEmpty(v any) bool {
	o, ok := v.(*jsonv.Object)
	return ok && o.Len() == 0
}

func (c *ctx) shouldClean(key string, schema any) bool {
	if items := get(schema, "items"); jsonv.Truthy(items) {
		schema = items
	}
	always := jsonv.Truthy(c.g.opt("alwaysFakeOptionals"))
	isRequired := always
	if req, ok := get(schema, "required").([]any); ok && includesString(req, key) {
		isRequired = true
	}
	_, thunk := get(schema, "thunk").(thunkFn)
	wasCleaned := thunk
	if ap := get(schema, "additionalProperties"); jsonv.Truthy(ap) {
		if _, ok := get(ap, "thunk").(thunkFn); ok {
			wasCleaned = true
		}
	}
	return !isRequired && !wasCleaned
}

// clean is utils.clean: empty objects and undefined values go, unless required.
func (c *ctx) clean(obj any, schema any, isArr bool) any {
	switch x := obj.(type) {
	case []any:
		var items any = jsonv.Undefined{}
		if !jsonv.Nullish(schema) {
			items = get(schema, "items")
		}
		out := []any{}
		for _, v := range x {
			if r := c.clean(v, items, true); !isUndef(r) {
				out = append(out, r)
			}
		}
		return out
	case *jsonv.Object:
		if x == nil {
			return obj
		}
		for _, k := range append([]string(nil), x.Keys()...) {
			v := x.Value(k)
			if isEmpty(v) {
				if c.shouldClean(k, schema) {
					x.Delete(k)
				}
			} else {
				sub := schema
				if props, ok := get0(schema, "properties").(*jsonv.Object); ok && jsonv.Truthy(props.Value(k)) {
					sub = props.Value(k)
				}
				value := c.clean(v, sub, false)
				if !isEmpty(value) {
					x.Set(k, value)
				}
			}
			if x.Has(k) && isUndef(x.Value(k)) {
				x.Delete(k)
			}
		}
		if x.Len() == 0 && isArr {
			return jsonv.Undefined{}
		}
		return x
	}
	return obj
}

// get0 is `schema && schema.properties`.
func get0(schema any, key string) any {
	if !jsonv.Truthy(schema) {
		return jsonv.Undefined{}
	}
	return get(schema, key)
}

// getLocalRef is utils.getLocalRef.
func (c *ctx) getLocalRef(obj any, path string, refs map[string]any) any {
	decoded, err := js.DecodeURIComponent(js.S(path))
	if err != nil {
		throwJS("URIError", "URI malformed")
	}
	path = decoded.String()
	if r, ok := refs[path]; ok && jsonv.Truthy(r) {
		return clone(r)
	}
	if c.g.RefRoot != nil && strings.HasPrefix(path, "#/") {
		obj = c.refRoot()
	}
	keyElements := strings.Split(strings.Replace(path, "#/", "/", 1), "/")
	var schema any = obj
	if ref, ok := get(obj, "$ref").(string); ok && ref != "" {
		if r := refs[ref]; jsonv.Truthy(r) {
			schema = r
		}
	}
	if strings.Contains(path, "#/") {
		if r := refs[keyElements[0]]; jsonv.Truthy(r) {
			schema = r
			keyElements = keyElements[1:]
		}
	}
	if len(keyElements) > 0 && keyElements[0] == "" {
		keyElements = keyElements[1:]
	}
	for jsonv.Truthy(schema) && len(keyElements) > 0 {
		prop := keyElements[0]
		keyElements = keyElements[1:]
		if c.g.RefRoot != nil {
			// A document's pointers escape "/" and "~" (RFC 6901).
			prop = strings.ReplaceAll(strings.ReplaceAll(prop, "~1", "/"), "~0", "~")
		}
		next := get(schema, prop)
		if !jsonv.Truthy(next) {
			throwJS("Error", "Prop not found: "+prop+" ("+path+")")
		}
		schema = next
	}
	return schema
}
