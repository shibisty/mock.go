package jsf

// types/*.mjs and generators/*.mjs

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"mock/internal/jsonv"
)

type typeFn func(c *ctx, value *jsonv.Object, path []string) any

var typeFns map[string]typeFn

func init() {
	typeFns = map[string]typeFn{
		"boolean": func(c *ctx, _ *jsonv.Object, _ []string) any { return c.g.random() > 0.5 },
		"null":    func(*ctx, *jsonv.Object, []string) any { return nil },
		"array":   (*ctx).arrayType,
		"integer": (*ctx).integerType,
		"number":  (*ctx).numberType,
		"object":  (*ctx).objectType,
		"string":  (*ctx).stringType,
	}
}

func appendPath(path []string, parts ...string) []string {
	return append(append([]string{}, path...), parts...)
}

func (c *ctx) integerType(value *jsonv.Object, path []string) any {
	return math.Floor(num(c.numberType(value.Clone(), path)))
}

var decimalsRe = regexp.MustCompile(`e-(\d)|\.(\d+)$`)

func (c *ctx) numberType(value *jsonv.Object, _ []string) any {
	g := c.g
	minV, maxV := value.Value("minimum"), value.Value("maximum")
	min, max := minInteger, maxInteger
	if !isUndef(minV) && num(minV) != -math.MaxFloat64 {
		min = num(minV)
	}
	if !isUndef(maxV) && num(maxV) != math.MaxFloat64 {
		max = num(maxV)
	}
	multipleOfV := value.Value("multipleOf")
	multipleOf := num(multipleOfV)
	hasMultiple := jsonv.Truthy(multipleOfV)
	if hasMultiple {
		if m := decimalsRe.FindStringSubmatch(jsonv.ToString(multipleOfV)); m != nil {
			n := (float64(g.mathRandom()*g.num2(0, 10)) + 1) * multipleOf
			truncate := float64(len(m[2]))
			if m[1] != "" {
				truncate, _ = strconv.ParseFloat(m[1], 64)
			}
			result := parseFloatJS(toFixed(n, truncate))
			base := g.num2(min, max-1)
			if !strings.Contains(jsonv.NumberString(result), ".") {
				return toExponential(base + result)
			}
			return base + result
		}
	}
	if hasMultiple {
		max = math.Floor(max/multipleOf) * multipleOf
		min = math.Ceil(min/multipleOf) * multipleOf
	}
	step := 1.0
	if hasMultiple {
		step = multipleOf
	}
	if jsonv.Truthy(value.Value("exclusiveMinimum")) && min == num(minV) {
		min += step
	}
	if jsonv.Truthy(value.Value("exclusiveMaximum")) && max == num(maxV) {
		max -= step
	}
	if min > max {
		return math.NaN()
	}
	if hasMultiple {
		base := g.num2(math.Floor(min/multipleOf), math.Floor(max/multipleOf)) * multipleOf
		for base < min {
			base += multipleOf
		}
		return base
	}
	return g.number(min, max, jsonv.Undefined{}, jsonv.Undefined{}, value.Value("type") != "integer")
}

var lipsumWords = []string{"Lorem", "ipsum", "dolor", "sit", "amet", "consectetur", "adipisicing", "elit", "sed", "do", "eiusmod", "tempor", "incididunt", "ut", "labore", "et", "dolore", "magna", "aliqua", "Ut", "enim", "ad", "minim", "veniam", "quis", "nostrud", "exercitation", "ullamco", "laboris", "nisi", "ut", "aliquip", "ex", "ea", "commodo", "consequat", "Duis", "aute", "irure", "dolor", "in", "reprehenderit", "in", "voluptate", "velit", "esse", "cillum", "dolore", "eu", "fugiat", "nulla", "pariatur", "Excepteur", "sint", "occaecat", "cupidatat", "non", "proident", "sunt", "in", "culpa", "qui", "officia", "deserunt", "mollit", "anim", "id", "est", "laborum"}

// words is generators/words.mjs.
func (g *Generator) words(length float64) []string {
	return jsSlice(shuffle(g, lipsumWords), length)
}

func (g *Generator) produce() string {
	return strings.Join(g.words(g.num2(1, 5)), " ")
}

// thunk is generators/thunk.mjs: lorem ipsum between min and max characters.
func (g *Generator) thunk(min, max float64) string {
	lo := math.Max(0, min)
	hi := g.num2(lo, max)
	result := g.produce()
	for float64(jsLen(result)) < lo {
		result += g.produce()
	}
	if float64(jsLen(result)) > hi {
		result = substr(result, 0, int(hi))
	}
	return result
}

const fragment = `[a-zA-Z][a-zA-Z0-9+-.]*`
const uriPattern = `https?://{hostname}(?:` + fragment + `)+`
const paramPattern = `(?:\?([a-z]{1,7}(=\w{1,5})?&){0,3})?`

var coreFormats = map[string]string{
	"email":         `[a-zA-Z\d][a-zA-Z\d-]{1,13}[a-zA-Z\d]@{hostname}`,
	"hostname":      `[a-zA-Z]{1,33}\.[a-z]{2,4}`,
	"ipv6":          `[a-f\d]{4}(:[a-f\d]{4}){7}`,
	"uri":           uriPattern,
	"slug":          `[a-zA-Z\d_-]+`,
	"uri-reference": uriPattern + paramPattern,
	"uri-template":  strings.Replace(uriPattern, "(?:", `(?:/\{[a-z][:a-zA-Z0-9-]*\}|`, 1),
	"json-pointer":  `(/(?:` + strings.Replace(fragment, "]*", "/]*", 1) + `|~[01]))+`,
	"uuid":          `^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$`,
	"duration":      `^P(?!$)((\d+Y)?(\d+M)?(\d+D)?(T(?=\d)(\d+H)?(\d+M)?(\d+S)?)?|(\d+W)?)$`,
}

func init() {
	coreFormats["iri"] = coreFormats["uri-reference"]
	coreFormats["iri-reference"] = coreFormats["uri-reference"]
	coreFormats["idn-email"] = coreFormats["email"]
	coreFormats["idn-hostname"] = coreFormats["hostname"]
}

// coreFormat is generators/coreFormat.mjs: a built-in format from its pattern, with the
// first {name} inside replaced by that format.
func (g *Generator) coreFormat(name string) string {
	s := g.randexp(coreFormats[name])
	for i := 0; i < len(s); i++ {
		if s[i] != '{' {
			continue
		}
		end := strings.IndexByte(s[i:], '}')
		if end < 0 {
			break
		}
		key := s[i+1 : i+end]
		if _, ok := coreFormats[key]; ok && key != "" {
			return s[:i] + g.randexp(coreFormats[key]) + s[i+end+1:]
		}
	}
	return s
}

func (c *ctx) generateFormat(value *jsonv.Object, invalid func() any) any {
	g := c.g
	format := value.Value("format")
	switch format {
	case "date-time", "datetime":
		return g.date().toISOString()
	case "date":
		return g.date().toISOString()[:10]
	case "time":
		return substr(g.date().toISOString(), 11, 1<<30)
	case "ipv4":
		parts := make([]string, 4)
		for i := range parts {
			parts[i] = jsonv.NumberString(g.num2(0, 255))
		}
		return strings.Join(parts, ".")
	case "regex":
		return ".+?"
	case "email", "hostname", "ipv6", "uri", "uri-reference", "iri", "iri-reference", "idn-email",
		"idn-hostname", "json-pointer", "slug", "uri-template", "uuid", "duration":
		return g.coreFormat(format.(string))
	}
	if jsonv.Truthy(g.opt("failOnInvalidFormat")) {
		throwJS("Error", "unknown registry key "+short(format))
	}
	return invalid()
}

func (c *ctx) stringType(value *jsonv.Object, _ []string) any {
	g := c.g
	return c.typecast("string", value, func(opts map[string]float64) any {
		if jsonv.Truthy(value.Value("format")) {
			return c.generateFormat(value, func() any { return g.thunk(opts["minLength"], opts["maxLength"]) })
		}
		if p := value.Value("pattern"); jsonv.Truthy(p) {
			return g.randexp(jsonv.ToString(p))
		}
		return g.thunk(opts["minLength"], opts["maxLength"])
	})
}

// arrayType is types/array.mjs.
func (c *ctx) arrayType(value *jsonv.Object, path []string) any {
	g := c.g
	items := []any{}
	if !jsonv.Truthy(value.Value("items")) && !jsonv.Truthy(value.Value("additionalItems")) {
		if hasProperties(value, "minItems", "maxItems", "uniqueItems") {
			if !strictEqual(value.Value("minItems"), 0.0) || !strictEqual(value.Value("maxItems"), 0.0) {
				panic(parseError("missing items for "+short(value), path))
			}
		}
		return items
	}
	if tuple, ok := value.Value("items").([]any); ok {
		out := make([]any, len(tuple))
		for i, item := range tuple {
			out[i] = c.traverse(item, appendPath(path, "items", strconv.Itoa(i)), jsonv.Undefined{})
		}
		return out
	}
	minItems, maxItems := value.Value("minItems"), value.Value("maxItems")
	defMin, defMax := g.opt("minItems"), g.opt("maxItems")
	if jsonv.Truthy(defMin) {
		if isUndef(minItems) {
			minItems = defMin
		} else {
			minItems = math.Min(num(defMin), num(minItems))
		}
	}
	if jsonv.Truthy(defMax) {
		if isUndef(maxItems) {
			maxItems = defMax
		} else {
			maxItems = math.Min(num(defMax), num(maxItems))
		}
		if jsonv.Truthy(maxItems) && num(maxItems) > num(defMax) {
			maxItems = defMax
		}
		if jsonv.Truthy(minItems) && num(minItems) > num(defMax) {
			minItems = maxItems
		}
	}
	optionalsProbability := g.opt("optionalsProbability")
	if g.opt("alwaysFakeOptionals") == true {
		optionalsProbability = 1.0
	}
	fixed := jsonv.Truthy(g.opt("alwaysFakeOptionals")) || jsonv.Truthy(g.opt("fixedProbabilities"))

	length := g.number(minItems, maxItems, 0.0, 5.0, false)
	if optionalsProbability != nil {
		op := num(optionalsProbability)
		var n float64
		if fixed {
			base := num(maxItems)
			if !jsonv.Truthy(maxItems) {
				base = length
			}
			n = jsRound(float64(base * op)) // float64: no FMA with jsRound inlined on arm64
		} else {
			n = math.Abs(g.number(minItems, maxItems, jsonv.Undefined{}, jsonv.Undefined{}, false) * op)
		}
		floor := 0.0
		if jsonv.Truthy(minItems) {
			floor = num(minItems)
		}
		length = jsMax(n, floor)
	}

	var sample any = jsonv.NewObject()
	if ai := value.Value("additionalItems"); typeofObject(ai) {
		sample = ai
	}
	itemSchema := func() any {
		if it := value.Value("items"); jsonv.Truthy(it) {
			return it
		}
		return sample
	}
	for current := 0; float64(current) < length; current++ {
		items = append(items, c.traverse(itemSchema(), appendPath(path, "items", strconv.Itoa(current)), jsonv.Undefined{}))
	}
	if contains := value.Value("contains"); jsonv.Truthy(contains) && length > 0 {
		idx := int(g.num2(0, length-1))
		v := c.traverse(contains, appendPath(path, "items", strconv.Itoa(idx)), jsonv.Undefined{})
		for len(items) <= idx {
			items = append(items, jsonv.Undefined{})
		}
		items[idx] = v
	}
	if jsonv.Truthy(value.Value("uniqueItems")) {
		return c.unique(appendPath(path, "items"), items, itemSchema)
	}
	return items
}

func (c *ctx) unique(path []string, items []any, itemSchema func() any) []any {
	var tmp []any
	var seen []string
	walk := func(v any) bool {
		j, ok := jsonv.Stringify(v)
		if !ok {
			j = "\x00undefined"
		}
		for _, s := range seen {
			if s == j {
				return false
			}
		}
		seen = append(seen, j)
		tmp = append(tmp, v)
		return true
	}
	for _, it := range items {
		walk(it)
	}
	limit := 100
	for len(tmp) != len(items) {
		if !walk(c.traverse(itemSchema(), path, jsonv.Undefined{})) {
			limit--
		}
		if limit == 0 {
			break
		}
	}
	if tmp == nil {
		tmp = []any{}
	}
	return tmp
}

// anyType is the schema for additional properties: { type: ALLOWED_TYPES }.
func (c *ctx) anyType() *jsonv.Object {
	if c.anyTypeSchema == nil {
		c.anyTypeSchema = jsonv.FromPairs(jsonv.Pair{Key: "type", Value: []any{"integer", "number", "string", "boolean"}})
	}
	return c.anyTypeSchema
}

func (c *ctx) wordsOne() string { return strings.Join(c.g.words(1), ",") }

// objectType is types/object.mjs.
func (c *ctx) objectType(value *jsonv.Object, path []string) any {
	g := c.g
	props := jsonv.NewObject()
	properties, _ := value.Value("properties").(*jsonv.Object)
	if properties == nil {
		properties = jsonv.NewObject()
	}
	patternProperties, _ := value.Value("patternProperties").(*jsonv.Object)
	if patternProperties == nil {
		patternProperties = jsonv.NewObject()
	}
	var required []string
	if req, ok := value.Value("required").([]any); ok {
		for _, r := range req {
			required = append(required, jsonv.ToString(r))
		}
	}
	allowsAdditional := value.Value("additionalProperties") != false
	propertyKeys := append([]string(nil), properties.Keys()...)
	patternKeys := append([]string(nil), patternProperties.Keys()...)
	var optional []string
	for _, k := range append(append([]string(nil), propertyKeys...), patternKeys...) {
		if !containsString(required, k) {
			optional = append(optional, k)
		}
	}
	allProperties := append(append([]string(nil), required...), optional...)

	var additional any
	switch ap := value.Value("additionalProperties"); {
	case !allowsAdditional:
		additional = ap
	case ap == true:
		additional = c.anyType()
	default:
		additional = ap
	}

	if !allowsAdditional && len(propertyKeys) == 0 && len(patternKeys) == 0 &&
		hasProperties(value, "minProperties", "maxProperties", "dependencies", "required") {
		return jsonv.NewObject()
	}

	if g.opt("requiredOnly") == true {
		for _, k := range required {
			if p := properties.Value(k); jsonv.Truthy(p) {
				props.Set(k, p)
			}
		}
		return c.traverse(props, appendPath(path, "properties"), value)
	}

	optionalsProbability := g.opt("optionalsProbability")
	if g.opt("alwaysFakeOptionals") == true {
		optionalsProbability = 1.0
	}
	fixed := jsonv.Truthy(g.opt("alwaysFakeOptionals")) || jsonv.Truthy(g.opt("fixedProbabilities"))
	fixedTrue := g.opt("alwaysFakeOptionals") == true || (!jsonv.Truthy(g.opt("alwaysFakeOptionals")) && g.opt("fixedProbabilities") == true)
	_ = fixed
	ignore, _ := g.opt("ignoreProperties").([]any)
	reuseProps := jsonv.Truthy(g.opt("reuseProperties"))
	fillProps := jsonv.Truthy(g.opt("fillProperties"))

	var max float64
	if mp := value.Value("maxProperties"); jsonv.Truthy(mp) {
		max = num(mp)
	} else {
		max = float64(len(allProperties))
		if allowsAdditional {
			max += g.num2(1, 5)
		}
	}
	minV := 0.0
	if mp := value.Value("minProperties"); jsonv.Truthy(mp) {
		minV = num(mp)
	}
	min := jsMax(minV, float64(len(required)))
	neededExtras := math.Max(0, float64(len(allProperties))-min)
	if len(allProperties) == 1 && len(required) == 0 {
		lo := 0.0
		if fillProps {
			lo = 1
		}
		min = jsMax(g.num2(lo, max), min)
	}
	if optionalsProbability != nil {
		op := num(optionalsProbability)
		if fixedTrue {
			neededExtras = jsRound((min - float64(len(required))) + float64(op*(float64(len(allProperties))-min)))
		} else {
			neededExtras = g.num2(min-float64(len(required)), op*(float64(len(allProperties))-min))
		}
	}
	extraRandomOrder := jsSlice(shuffle(g, optional), neededExtras)
	var extra []string
	for _, k := range optional {
		if containsString(extraRandomOrder, k) {
			extra = append(extra, k)
		}
	}
	limit := max
	if !(optionalsProbability != nil || float64(len(required)) == max) {
		limit = g.num2(0, max)
	}
	pickedProps := jsSlice(append(append([]string(nil), required...), jsSlice(shuffle(g, extra), limit)...), max)

	var defns []any
	type dep struct {
		prop   string
		values []any
	}
	var deps []dep
	if dependencies, ok := value.Value("dependencies").(*jsonv.Object); ok && dependencies != nil {
		for _, prop := range dependencies.Keys() {
			req := dependencies.Value(prop)
			if !containsString(pickedProps, prop) {
				continue
			}
			if list, ok := req.([]any); ok {
				for _, sub := range list {
					s := jsonv.ToString(sub)
					if !containsString(pickedProps, s) {
						pickedProps = append(pickedProps, s)
					}
				}
				continue
			}
			mix := get(req, "oneOf")
			if !jsonv.Truthy(mix) {
				mix = get(req, "anyOf")
			}
			if values, ok := mix.([]any); ok {
				deps = append(deps, dep{prop, values})
			} else {
				defns = append(defns, req)
			}
		}
		if len(defns) > 0 {
			value.Delete("dependencies")
			all := append(append([]any{}, defns...), value)
			return c.traverse(jsonv.FromPairs(jsonv.Pair{Key: "allOf", Value: all}), appendPath(path, "properties"), value)
		}
	}

	var skipped []string
	for _, key := range pickedProps {
		if p, ok := properties.Value(key).(*jsonv.Object); ok && p != nil {
			if n, ok := jsonv.Stringify(p.Value("not")); ok && (n == "{}" || n == "true") {
				continue
			}
		}
		ignored := false
		for _, ig := range ignore {
			if s, ok := ig.(string); ok && s == key {
				ignored = true
				break
			}
		}
		if ignored {
			skipped = append(skipped, key)
			continue
		}
		if additional == false && containsString(required, key) {
			props.Set(key, properties.Value(key))
		}
		if p := properties.Value(key); jsonv.Truthy(p) {
			props.Set(key, p)
		}
		found := false
		for _, pk := range patternKeys {
			if testPattern(pk, key) {
				found = true
				if cur := props.Value(key); jsonv.Truthy(cur) {
					merge(cur, patternProperties.Value(pk))
				} else {
					props.Set(g.randexp(key), patternProperties.Value(pk))
				}
			}
		}
		if !found {
			subschema := patternProperties.Value(key)
			if !jsonv.Truthy(subschema) {
				subschema = additional
			}
			if jsonv.Truthy(subschema) && additional != false {
				name := key
				if jsonv.Truthy(patternProperties.Value(key)) {
					name = g.randexp(key)
				}
				v := properties.Value(key)
				if !jsonv.Truthy(v) {
					v = subschema
				}
				props.Set(name, v)
			}
		}
	}

	current := float64(props.Len())
	if !fillProps {
		current += float64(len(skipped))
	}
	hash := func(suffix bool) string {
		p := `_?[_a-f\d]{1,3}`
		if suffix {
			p += `\$?`
		}
		return g.randexp(p)
	}
	get1 := func(from *[]string) (string, bool) {
		var one string
		has := false
		for {
			if len(*from) == 0 {
				break
			}
			one, has = (*from)[0], true
			*from = (*from)[1:]
			if !jsonv.Truthy(props.Value(one)) {
				break
			}
		}
		return one, has && one != ""
	}
	addProp := func() any {
		if jsonv.Truthy(additional) {
			return additional
		}
		return c.anyType()
	}

	minProps := min
	if allowsAdditional && len(required) == 0 {
		v := 0.0
		if optionalsProbability == nil || jsonv.Truthy(additional) {
			lo := 0.0
			if fillProps {
				lo = 1
			}
			v = g.num2(lo, max)
		}
		minProps = jsMax(v, min)
	}

	if len(extra) == 0 && !jsonv.Truthy(neededExtras) && allowsAdditional && fixedTrue && fillProps {
		limit := g.num2(0, max)
		for i := 0.0; i < limit; i++ {
			props.Set(c.wordsOne()+hash(false), addProp())
		}
	}

	for fillProps {
		if !(len(patternKeys) > 0 || allowsAdditional) {
			break
		}
		if current >= minProps {
			break
		}
		if allowsAdditional {
			if reuseProps && (float64(len(propertyKeys))-current) > minProps {
				count := 0
				var key string
				for {
					count++
					if count > 1000 {
						break
					}
					if k, ok := get1(&required); ok {
						key = k
					} else {
						key = jsonv.ToString(g.pickValue(toAny(propertyKeys)))
					}
					if isUndef(props.Value(key)) {
						break
					}
				}
				if isUndef(props.Value(key)) {
					props.Set(key, properties.Value(key))
					current++
				}
			} else if len(patternKeys) > 0 && !jsonv.Truthy(additional) {
				prop := jsonv.ToString(g.pickValue(toAny(patternKeys)))
				word := g.randexp(prop)
				if !jsonv.Truthy(props.Value(word)) {
					props.Set(word, patternProperties.Value(prop))
					current++
				}
			} else {
				word, ok := get1(&required)
				if !ok {
					word = c.wordsOne() + hash(false)
				}
				if !jsonv.Truthy(props.Value(word)) {
					props.Set(word, addProp())
					current++
				}
			}
		}
		for i := 0; current < min && i < len(patternKeys); i++ {
			key := patternKeys[i]
			word := g.randexp(key)
			if !jsonv.Truthy(props.Value(word)) {
				props.Set(word, patternProperties.Value(key))
				current++
			}
		}
	}

	if len(required) == 0 && (!allowsAdditional || optionalsProbability == false) {
		maximum := g.num2(min, max)
		queue := append([]string(nil), propertyKeys...)
		for current < maximum {
			if word, ok := get1(&queue); ok {
				props.Set(word, properties.Value(word))
			}
			current++
		}
	}

	sorted := props
	if sp := g.opt("sortProperties"); sp != nil {
		ks := append([]string(nil), props.Keys()...)
		if jsonv.Truthy(sp) {
			sortStrings(ks)
		} else {
			original := properties.Keys()
			position := func(k string) int {
				for i, o := range original {
					if o == k {
						return i
					}
				}
				return -1
			}
			stableSortBy(ks, func(a, b string) bool { return position(a) < position(b) })
		}
		sorted = jsonv.NewObject()
		for _, k := range ks {
			sorted.Set(k, props.Value(k))
		}
	}

	result := c.traverse(sorted, appendPath(path, "properties"), value)
	for _, d := range deps {
		for _, sub := range d.values {
			subProps := get(sub, "properties")
			if hasValue(get(subProps, d.prop), get(result, d.prop)) {
				for _, next := range keys(subProps) {
					if next != d.prop {
						merge(result, c.traverse(subProps, appendPath(path, "properties"), value))
					}
				}
				break
			}
		}
	}
	return result
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func toAny(list []string) []any {
	out := make([]any, len(list))
	for i, s := range list {
		out[i] = s
	}
	return out
}

func sortStrings(list []string) {
	stableSortBy(list, func(a, b string) bool { return compareUnits(a, b) < 0 })
}

func stableSortBy(list []string, less func(a, b string) bool) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && less(list[j], list[j-1]); j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}
