package pmjsf

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"mock/internal/jsonv"
	"mock/postman/internal/jsrt"
)

// ---- generators ----

func (g *Generator) booleanType() any { return g.Random() > 0.5 }

func (g *Generator) unique(path []string, items []any, value *jsonv.Object, sample any) []any {
	var tmp []any
	var seen []string
	walk := func(obj any) {
		s, ok := jsonv.Stringify(obj)
		key := s
		if !ok {
			key = "\x00undefined"
		}
		for _, x := range seen {
			if x == key {
				return
			}
		}
		seen = append(seen, key)
		tmp = append(tmp, obj)
	}
	for _, it := range items {
		walk(it)
	}
	limit := 10
	for len(tmp) != len(items) {
		sch := value.Value("items")
		if !jsrt.Truthy(sch) {
			sch = sample
		}
		walk(g.traverse(sch, path, nil))
		if limit == 0 {
			break
		}
		limit--
	}
	if tmp == nil {
		tmp = []any{}
	}
	return tmp
}

func (g *Generator) arrayType(value *jsonv.Object, path []string) any {
	items := []any{}
	if !(jsrt.Truthy(value.Value("items")) || jsrt.Truthy(value.Value("additionalItems"))) {
		if hasProperties(value, "minItems", "maxItems", "uniqueItems") {
			parseError("missing items for "+short(value), path)
		}
		return items
	}
	if tuple, ok := value.Value("items").([]any); ok {
		suspend := g.reuseCache != nil && jsrt.Truthy(value.Value("uniqueItems"))
		if suspend {
			g.suspend++
			defer func() { g.suspend-- }()
		}
		for key, item := range tuple {
			items = append(items, g.traverse(item, appendPath(path, "items", strconv.Itoa(key)), nil))
		}
		return items
	}
	minItems := value.Value("minItems")
	maxItems := value.Value("maxItems")
	if _, isNum := minItems.(float64); !isNum && jsrt.Truthy(maxItems) && jsrt.GreaterEq(maxItems, g.DefaultMinItems) {
		minItems = g.DefaultMinItems
	}
	if m, isNum := minItems.(float64); isNum && m > 0 {
		maxItems = minItems
	}
	if _, isNum := maxItems.(float64); !isNum {
		maxItems = g.DefaultMaxItems
	}
	if jsrt.IsUndef(minItems) {
		if !jsrt.Truthy(maxItems) {
			minItems = optMinItems
		} else {
			minItems = math.Min(optMinItems, jsrt.ToNumber(maxItems))
		}
	}
	if g.MaxItems != 0 {
		if jsrt.Truthy(maxItems) && jsrt.Greater(maxItems, g.MaxItems) {
			maxItems = g.MaxItems
		}
		if jsrt.Truthy(minItems) && jsrt.Greater(minItems, g.MaxItems) {
			minItems = maxItems
		}
	}
	var length float64
	if maxItems != nil && !jsrt.IsUndef(maxItems) {
		length = jsrt.Round(jsrt.ToNumber(maxItems) * optionalsProb)
	} else {
		length = g.number(jsrt.ToNumber(minItems), jsrt.ToNumber(maxItems), 1, 5, false)
	}
	var sample any = jsonv.NewObject()
	if ai, ok := value.Value("additionalItems").(*jsonv.Object); ok && ai != nil {
		sample = ai
	} else if value.Value("additionalItems") == nil && value.Has("additionalItems") {
		sample = nil
	}
	suspend := g.reuseCache != nil && jsrt.Truthy(value.Value("uniqueItems"))
	if suspend {
		g.suspend++
		defer func() { g.suspend-- }()
	}
	for current := float64(len(items)); current < length; current++ {
		sch := value.Value("items")
		if !jsrt.Truthy(sch) {
			sch = sample
		}
		items = append(items, g.traverse(sch, appendPath(path, "items", jsonv.NumberString(current)), nil))
	}
	if jsrt.Truthy(value.Value("uniqueItems")) && g.UseExamplesValue {
		return g.unique(appendPath(path, "items"), items, value, sample)
	}
	return items
}

func (g *Generator) numberType(value *jsonv.Object) any {
	var min, max any = minInteger, maxInteger
	if v := value.Value("minimum"); defined(v) {
		min = v
	}
	if v := value.Value("maximum"); defined(v) {
		max = v
	}
	multipleOf := value.Value("multipleOf")
	if jsrt.Truthy(multipleOf) {
		m := jsrt.ToNumber(multipleOf)
		max = math.Floor(jsrt.ToNumber(max)/m) * m
		min = math.Ceil(jsrt.ToNumber(min)/m) * m
	}
	min = handleExclusiveMinimum(value, min)
	max = handleExclusiveMaximum(value, max)
	if jsrt.Greater(min, max) {
		return math.NaN()
	}
	minF, maxF := jsrt.ToNumber(min), jsrt.ToNumber(max)
	if jsrt.Truthy(multipleOf) {
		m := jsrt.ToNumber(multipleOf)
		if !strings.Contains(jsrt.ToString(multipleOf), ".") {
			base := g.num(math.Floor(minF/m), math.Floor(maxF/m)) * m
			for base < minF {
				switch x := value.Value("multipleOf").(type) {
				case float64:
					base += x
				default:
					// string concatenation: base becomes a string and the loop ends
					return jsrt.ToString(base) + jsrt.ToString(x)
				}
			}
			return base
		}
		boundary := (maxF - minF) / m
		for {
			n := g.num(0, boundary) * m
			fix := math.Mod(n/m, 1)
			if fix == 0 {
				return n
			}
		}
	}
	return g.number(minF, maxF, math.NaN(), math.NaN(), true)
}

func (g *Generator) integerType(value *jsonv.Object) any {
	generated := g.numberType(value)
	f, ok := generated.(float64)
	if !ok {
		f = jsrt.ToNumber(generated)
	}
	if f > 0 {
		return math.Floor(f)
	}
	return math.Ceil(f)
}

func (g *Generator) produce() string {
	g.num(1, 5)
	return "string"
}

// thunk is thunkGenerator(min, max); undefined arguments take the defaults 6 and 140.
func (g *Generator) thunk(minV, maxV any) string {
	min := 6.0
	if defined(minV) {
		min = jsrt.ToNumber(minV)
	}
	max := 140.0
	if defined(maxV) {
		max = jsrt.ToNumber(maxV)
	}
	min = math.Max(0, min)
	max = g.num(min, max)
	result := g.produce()
	for float64(jsrt.UTF16Len(result)) < min {
		result += g.produce()
	}
	if float64(jsrt.UTF16Len(result)) > max {
		result = jsrt.Substr(result, 0, int(max))
	}
	return result
}

func (g *Generator) dateTime() string { return g.date().toISOString() }

const fragment = `[a-zA-Z][a-zA-Z0-9+-.]*`

var (
	uriPattern   = `https?://{hostname}(?:` + fragment + `)+`
	paramPattern = `(?:\?([a-z]{1,7}(=\w{1,5})?&){0,3})?`
	regexps      = map[string]string{
		"email":         `[a-zA-Z\d][a-zA-Z\d-]{1,13}[a-zA-Z\d]@{hostname}`,
		"hostname":      `[a-zA-Z]{1,33}\.[a-z]{2,4}`,
		"ipv6":          `[a-f\d]{4}(:[a-f\d]{4}){7}`,
		"uri":           uriPattern,
		"slug":          `[a-zA-Z\d_-]+`,
		"uri-reference": uriPattern + paramPattern,
		"uri-template":  strings.Replace(uriPattern, "(?:", `(?:/\{[a-z][a-zA-Z0-9]*\}|`, 1),
		"json-pointer":  `(/(?:` + strings.Replace(fragment, "]*", "/]*", 1) + `|~[01]))+`,
		"uuid":          `^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$`,
	}
	coreKeyRe = regexp.MustCompile(`\{(\w+)\}`)
)

func init() {
	regexps["iri"] = regexps["uri-reference"]
	regexps["iri-reference"] = regexps["uri-reference"]
	regexps["idn-email"] = regexps["email"]
	regexps["idn-hostname"] = regexps["hostname"]
}

func (g *Generator) coreFormat(name string) string {
	s := g.randexp(regexps[name])
	if loc := coreKeyRe.FindStringSubmatchIndex(s); loc != nil {
		key := s[loc[2]:loc[3]]
		var rep string
		if re, ok := regexps[key]; ok {
			rep = g.randexp(re)
		} else {
			rep = g.randexp(nil)
		}
		s = s[:loc[0]] + rep + s[loc[1]:]
	}
	return s
}

func (g *Generator) generateFormat(value *jsonv.Object, invalid func() any) any {
	switch value.Value("format") {
	case "date-time", "datetime":
		return g.dateTime()
	case "date":
		return jsrt.Substring(g.dateTime(), 0, 10)
	case "time":
		s := g.dateTime()
		return jsrt.Substring(s, 11, jsrt.UTF16Len(s))
	case "ipv4":
		parts := make([]string, 4)
		for i := range parts {
			parts[i] = jsonv.NumberString(g.num(0, 255))
		}
		return strings.Join(parts, ".")
	case "regex":
		return ".+?"
	case "email", "hostname", "ipv6", "uri", "uri-reference", "iri", "iri-reference", "idn-email", "idn-hostname", "json-pointer", "slug", "uri-template", "uuid":
		return g.coreFormat(value.Value("format").(string))
	}
	// failOnInvalidFormat is false
	return invalid()
}

func (g *Generator) stringType(value *jsonv.Object) any {
	return g.typecast(value, func(minLength, maxLength any) any {
		if jsrt.Truthy(value.Value("format")) {
			return g.generateFormat(value, func() any { return g.thunk(minLength, maxLength) })
		}
		if p := value.Value("pattern"); jsrt.Truthy(p) {
			return g.randexp(p)
		}
		return g.thunk(minLength, maxLength)
	})
}

// anyType is { type: ['string', 'number', 'integer', 'boolean'] }; a new object each time it
// is used, since generation may mutate it.
func anyType() *jsonv.Object {
	o := jsonv.NewObject()
	o.Set("type", []any{"string", "number", "integer", "boolean"})
	return o
}

var anyTypeShared = anyType()

func stringList(v any) []string {
	var out []string
	out = append(out, jsrt.Keys(v)...)
	return out
}

func indexOfString(list []string, s string) int {
	for i, e := range list {
		if e == s {
			return i
		}
	}
	return -1
}

func (g *Generator) objectType(value *jsonv.Object, path []string) any {
	props := jsonv.NewObject()
	properties := value.Value("properties")
	if !jsrt.Truthy(properties) {
		properties = jsonv.NewObject()
	}
	patternProperties := value.Value("patternProperties")
	if !jsrt.Truthy(patternProperties) {
		patternProperties = jsonv.NewObject()
	}
	var requiredProperties []string
	var requiredValues []any
	if req, ok := value.Value("required").([]any); ok {
		requiredValues = append([]any(nil), req...)
		for _, r := range req {
			requiredProperties = append(requiredProperties, jsrt.ToString(r))
		}
	}
	allowsAdditional := !jsrt.StrictEqual(value.Value("additionalProperties"), false)
	propertyKeys := stringList(properties)
	patternPropertyKeys := stringList(patternProperties)
	reqIndex := func(k string) int {
		for i, r := range requiredValues {
			if jsrt.StrictEqual(r, k) {
				return i
			}
		}
		return -1
	}
	var optionalProperties []string
	for _, k := range append(append([]string(nil), propertyKeys...), patternPropertyKeys...) {
		if reqIndex(k) == -1 {
			optionalProperties = append(optionalProperties, k)
		}
	}
	allProperties := append(append([]string(nil), requiredProperties...), optionalProperties...)
	var additionalProperties any
	if allowsAdditional {
		if jsrt.StrictEqual(value.Value("additionalProperties"), true) {
			additionalProperties = anyTypeShared
		} else {
			additionalProperties = value.Value("additionalProperties")
		}
	} else {
		additionalProperties = value.Value("additionalProperties")
	}
	if !allowsAdditional && len(propertyKeys) == 0 && len(patternPropertyKeys) == 0 &&
		hasProperties(value, "minProperties", "maxProperties", "dependencies", "required") {
		return nil
	}
	// requiredOnly is false; alwaysFakeOptionals false; fixedProbabilities true;
	// optionalsProbability 1; no ignoreProperties; reuseProperties false; fillProperties true
	var max float64
	if mp := value.Value("maxProperties"); jsrt.Truthy(mp) {
		max = jsrt.ToNumber(mp)
	} else {
		extra := 0.0
		if allowsAdditional {
			extra = g.num(1, 5)
		}
		max = float64(len(allProperties)) + extra
	}
	minP := 0.0
	if mp := value.Value("minProperties"); jsrt.Truthy(mp) {
		minP = jsrt.ToNumber(mp)
	}
	min := math.Max(minP, float64(len(requiredProperties)))
	neededExtras := jsrt.Round((min - float64(len(requiredProperties))) + (optionalsProb * (float64(len(allProperties)) - min)))
	order := g.shuffle(optionalProperties)
	if neededExtras < float64(len(order)) {
		if neededExtras < 0 {
			order = order[:max0(len(order)+int(neededExtras))]
		} else {
			order = order[:int(neededExtras)]
		}
	}
	var extraProperties []string
	for _, k := range optionalProperties {
		if indexOfString(order, k) != -1 {
			extraProperties = append(extraProperties, k)
		}
	}
	all := append(append([]string(nil), requiredProperties...), extraProperties...)
	if max < float64(len(all)) {
		if max >= 0 {
			all = all[:int(max)]
		} else {
			all = all[:max0(len(all)+int(math.Ceil(max)))]
		}
	}
	propsList := all
	if deps, ok := value.Value("dependencies").(*jsonv.Object); ok && jsrt.Truthy(value.Value("dependencies")) {
		var defns []any
		for _, prop := range deps.Keys() {
			req := deps.Value(prop)
			if indexOfString(propsList, prop) != -1 {
				if arr, ok := req.([]any); ok {
					for _, sub := range arr {
						s := jsrt.ToString(sub)
						if indexOfString(propsList, s) == -1 {
							propsList = append(propsList, s)
						}
					}
				} else {
					defns = append(defns, req)
				}
			}
		}
		if len(defns) > 0 {
			value.Delete("dependencies")
			wrapper := jsonv.NewObject()
			wrapper.Set("allOf", append(defns, value))
			return g.traverseWith(wrapper, appendPath(path, "properties"), value)
		}
	}
	for _, key := range propsList {
		if jsrt.StrictEqual(additionalProperties, false) && reqIndex(key) != -1 {
			props.Set(key, jsrt.Prop(properties, key))
		}
		if jsrt.Truthy(jsrt.Prop(properties, key)) {
			props.Set(key, jsrt.Prop(properties, key))
		}
		found := false
		for _, pk := range patternPropertyKeys {
			re := compileJSRegExp(pk)
			if re.MatchString(key) {
				found = true
				if jsrt.Truthy(props.Value(key)) {
					if po, ok := props.Value(key).(*jsonv.Object); ok {
						g.merge(po, jsrt.Prop(patternProperties, pk))
					}
				} else {
					props.Set(g.randexp(key), jsrt.Prop(patternProperties, pk))
				}
			}
		}
		if !found {
			subschema := jsrt.Prop(patternProperties, key)
			if !jsrt.Truthy(subschema) {
				subschema = additionalProperties
			}
			if jsrt.Truthy(subschema) && !jsrt.StrictEqual(additionalProperties, false) {
				name := key
				if jsrt.Truthy(jsrt.Prop(patternProperties, key)) {
					name = g.randexp(key)
				}
				v := jsrt.Prop(properties, key)
				if !jsrt.Truthy(v) {
					v = subschema
				}
				props.Set(name, v)
			}
		}
	}
	current := float64(props.Len())
	get := func(from *[]string) string {
		one := ""
		has := false
		for {
			if len(*from) == 0 {
				break
			}
			one, has = (*from)[0], true
			*from = (*from)[1:]
			if !jsrt.Truthy(props.Value(one)) {
				break
			}
		}
		if !has {
			return ""
		}
		return one
	}
	minProps := min
	if allowsAdditional && len(requiredProperties) == 0 {
		r := 0.0
		if jsrt.Truthy(additionalProperties) {
			r = g.num(1, max)
		}
		minProps = math.Max(r, min)
	}
	propertyCount := 0
	for {
		if !(len(patternPropertyKeys) > 0 || allowsAdditional) {
			break
		}
		if current >= minProps {
			break
		}
		if allowsAdditional {
			if len(patternPropertyKeys) > 0 && !jsrt.Truthy(additionalProperties) {
				prop := patternPropertyKeys[g.pick(len(patternPropertyKeys))]
				word := g.randexp(prop)
				if !jsrt.Truthy(props.Value(word)) {
					props.Set(word, jsrt.Prop(patternProperties, prop))
					current++
				}
			} else {
				word := get(&requiredProperties)
				if word == "" {
					word = "key_" + strconv.Itoa(propertyCount)
					propertyCount++
				}
				if !jsrt.Truthy(props.Value(word)) {
					if jsrt.Truthy(additionalProperties) {
						props.Set(word, additionalProperties)
					} else {
						props.Set(word, anyTypeShared)
					}
					current++
				}
			}
		}
		for i := 0; current < min && i < len(patternPropertyKeys); i++ {
			k := patternPropertyKeys[i]
			word := g.randexp(k)
			if !jsrt.Truthy(props.Value(word)) {
				props.Set(word, jsrt.Prop(patternProperties, k))
				current++
			}
		}
	}
	if len(requiredProperties) == 0 && !allowsAdditional {
		maximum := g.num(min, max)
		pk := append([]string(nil), propertyKeys...)
		for current < maximum {
			word := get(&pk)
			if word != "" {
				props.Set(word, jsrt.Prop(properties, word))
			}
			current++
		}
	}
	return g.traverseWith(props, appendPath(path, "properties"), value)
}

func max0(n int) int {
	if n < 0 {
		return 0
	}
	return n
}

var jsRegexpCache = map[string]*regexp.Regexp{}

// compileJSRegExp is new RegExp(source) for the patterns Go's regexp understands; others
// match nothing.
func compileJSRegExp(src string) *regexp.Regexp {
	if re, ok := jsRegexpCache[src]; ok {
		return re
	}
	re, err := regexp.Compile(src)
	if err != nil {
		re = regexp.MustCompile(`$.^`)
	}
	jsRegexpCache[src] = re
	return re
}

// ---- dates ----

type jsDate float64

const msPerDay = 86400000

func timeClip(t float64) jsDate {
	if math.IsNaN(t) || math.IsInf(t, 0) || math.Abs(t) > 8.64e15 {
		return jsDate(math.NaN())
	}
	return jsDate(math.Trunc(t) + 0)
}

func (d jsDate) toISOString() string {
	t := float64(d)
	if math.IsNaN(t) {
		jsrt.Throw("RangeError", "Invalid time value")
	}
	ms := int64(t)
	days := floorDiv(ms, msPerDay)
	rem := ms - days*msPerDay
	y, m, dd := civilFromDays(days)
	year := ""
	switch {
	case y >= 0 && y <= 9999:
		year = fmt.Sprintf("%04d", y)
	case y < 0:
		year = fmt.Sprintf("-%06d", -y)
	default:
		year = fmt.Sprintf("+%06d", y)
	}
	return fmt.Sprintf("%s-%02d-%02dT%02d:%02d:%02d.%03dZ", year, m, dd,
		rem/3600000, rem/60000%60, rem/1000%60, rem%1000)
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}

func civilFromDays(z int64) (y int64, m, d int) {
	z += 719468
	era := floorDiv(z, 146097)
	doe := z - era*146097
	yoe := (doe - doe/1460 + doe/36524 - doe/146096) / 365
	y = yoe + era*400
	doy := doe - (365*yoe + yoe/4 - yoe/100)
	mp := (5*doy + 2) / 153
	d = int(doy - (153*mp+2)/5 + 1)
	if mp < 10 {
		m = int(mp + 3)
	} else {
		m = int(mp - 9)
	}
	if m <= 2 {
		y++
	}
	return
}

// toRadix36 is Number.prototype.toString(36) for a value in [0, 1) (V8's
// DoubleToRadixCString).
func toRadix36(value float64) string {
	const radix = 36
	const chars = "0123456789abcdefghijklmnopqrstuvwxyz"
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
			if fraction > 0.5 || (fraction == 0.5 && (digit&1) == 1) {
				if fraction+delta > 1 {
					// round up and propagate the carry
					for {
						i := len(buf) - 1
						if buf[i] == '.' {
							integer++
							break
						}
						c := buf[i]
						d := strings.IndexByte(chars, c)
						if d+1 < radix {
							buf[i] = chars[d+1]
							break
						}
						buf = buf[:i]
					}
					break
				}
			}
			if fraction < delta {
				break
			}
		}
	}
	intPart := ""
	for {
		d := int(math.Mod(integer, radix))
		intPart = string(chars[d]) + intPart
		integer = math.Floor(integer / radix)
		if integer < 1 {
			break
		}
	}
	return intPart + string(buf)
}
