// Package ajv validates JSON values against JSON Schemas the way Ajv 8 does with the
// options Prism uses (allErrors, allowUnionTypes, strict: false, ajv-formats), reporting
// the same errors in the same order with the same messages.
//
// Supported dialects are draft-07 (Ajv's default), 2019-09 and 2020-12.
package ajv

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"mock/internal/jsonv"
)

// Draft is a JSON Schema dialect.
type Draft int

// Dialects.
const (
	Draft7 Draft = iota
	Draft2019
	Draft2020
)

// DraftOf picks the Ajv instance for a $schema value, as Prism's assignAjvInstance does.
func DraftOf(schema string) Draft {
	switch {
	case draft2019Re.MatchString(schema):
		return Draft2019
	case draft2020Re.MatchString(schema):
		return Draft2020
	}
	return Draft7
}

var (
	draft2019Re = regexp.MustCompile(`^https?://json-schema.org/draft/2019-09/schema#?$`)
	draft2020Re = regexp.MustCompile(`^https?://json-schema.org/draft/2020-12/schema#?$`)
)

// Options configures a validation.
type Options struct {
	Draft  Draft
	Coerce bool // coerceTypes: true
	// Root resolves "#..." references; nil means the schema itself.
	Root any
	// JSRegexp runs patterns with JavaScript's u-mode syntax, lookaround and
	// back-references included.
	JSRegexp bool
	// MetaSchema makes a schema that is invalid against the draft-07 meta-schema fail to
	// compile, as Ajv's validateSchema option does.
	MetaSchema bool
	// AjvFormats checks date-time as ajv-formats 2.1.1 does (a missing time zone passes),
	// without Prism's fix.
	AjvFormats bool
}

// Error is an Ajv ErrorObject.
type Error struct {
	InstancePath string
	Keyword      string
	Message      string
	// Params carries the params Prism reads.
	AllowedValues       []any
	HasAllowedValues    bool
	AdditionalProperty  string
	HasAdditional       bool
	UnevaluatedProperty string
	HasUnevaluated      bool
	// SchemaPath is Ajv's schemaPath ("#/properties/a/type").
	SchemaPath string
	// PropertyName is set for errors of a propertyNames schema.
	PropertyName    string
	HasPropertyName bool
}

// ErrCompile is returned when Ajv would refuse to compile the schema.
var ErrCompile = errors.New("ajv: schema does not compile")

// Validate validates data (which coercion may change; the new value is returned).
func Validate(schema, data any, opts Options) ([]Error, any, error) {
	v := &validator{opts: opts, root: opts.Root, patterns: map[string]matcher{}}
	if v.root == nil {
		v.root = schema
	}
	if err := v.check(schema, 0, map[any]bool{}); err != nil {
		return nil, data, err
	}
	if opts.MetaSchema {
		meta := metaSchema()
		if errs, _, err := Validate(meta, schema, Options{Draft: Draft7, AjvFormats: true, JSRegexp: opts.JSRegexp, Root: meta}); err != nil || len(errs) > 0 {
			return nil, data, ErrCompile
		}
	}
	var out any
	var verr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				if r == errTooDeep {
					verr = ErrCompile
					return
				}
				panic(r)
			}
		}()
		_, out, _ = v.validate(schema, data, state{path: "", spath: "#", createErrors: true, allErrors: true})
	}()
	if verr != nil {
		return nil, data, verr
	}
	return v.errors, out, nil
}

var errTooDeep = errors.New("too deep")

type validator struct {
	opts     Options
	root     any
	errors   []Error
	depth    int
	patterns map[string]matcher
}

type state struct {
	path         string
	spath        string // the schema path errors report (Ajv's schemaPath)
	createErrors bool
	allErrors    bool
}

// evaluated tracks evaluated properties and items for unevaluated*.
type evaluated struct {
	allProps bool
	props    map[string]bool
	allItems bool
	items    int
}

func (e *evaluated) merge(o evaluated) {
	if o.allProps {
		e.allProps = true
	}
	for k := range o.props {
		if e.props == nil {
			e.props = map[string]bool{}
		}
		e.props[k] = true
	}
	if o.allItems {
		e.allItems = true
	}
	if o.items > e.items {
		e.items = o.items
	}
}

func (v *validator) report(st state, keyword, message string, fill func(*Error)) {
	if !st.createErrors {
		return
	}
	e := Error{InstancePath: st.path, Keyword: keyword, Message: message, SchemaPath: st.spath + "/" + keyword}
	if fill != nil {
		fill(&e)
	}
	v.errors = append(v.errors, e)
}

func escapeSegment(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}

func (st state) child(seg string) state {
	st.path += "/" + escapeSegment(seg)
	return st
}

// at extends the schema path.
func (st state) at(segs ...string) state {
	for _, s := range segs {
		st.spath += "/" + escapeSegment(s)
	}
	return st
}

// ---- types ----

var jsonTypes = map[string]bool{"string": true, "number": true, "integer": true, "boolean": true, "object": true, "array": true, "null": true}

func schemaTypes(s *jsonv.Object) []string {
	var types []string
	switch t := s.Value("type").(type) {
	case string:
		types = []string{t}
	case []any:
		for _, e := range t {
			str, _ := e.(string)
			types = append(types, str)
		}
	}
	has := false
	for _, t := range types {
		if t == "null" {
			has = true
		}
	}
	if !has && s.Value("nullable") == true {
		types = append(types, "null")
	}
	return types
}

func hasType(data any, t string) bool {
	switch t {
	case "null":
		return data == nil
	case "array":
		_, ok := data.([]any)
		return ok
	case "object":
		_, ok := data.(*jsonv.Object)
		return ok
	case "integer":
		f, ok := data.(float64)
		return ok && !math.IsNaN(f) && (math.IsInf(f, 0) || math.Mod(f, 1) == 0)
	case "number":
		_, ok := data.(float64)
		return ok
	case "string":
		_, ok := data.(string)
		return ok
	case "boolean":
		_, ok := data.(bool)
		return ok
	}
	return false
}

func hasAnyType(data any, types []string) bool {
	for _, t := range types {
		if hasType(data, t) {
			return true
		}
	}
	return false
}

// ---- keyword groups ----

type group struct {
	typ      string // "" for keywords that apply to any type
	keywords []string
}

func (v *validator) groups() []group {
	untyped := []string{"$ref", "const", "enum", "not", "anyOf", "oneOf", "allOf", "if"}
	if v.opts.Draft != Draft7 {
		untyped = append([]string{"$recursiveRef", "$dynamicRef"}, untyped...)
	}
	array := []string{"maxItems", "minItems", "additionalItems", "items", "contains", "uniqueItems"}
	if v.opts.Draft == Draft2020 {
		array = []string{"maxItems", "minItems", "prefixItems", "items", "contains", "uniqueItems"}
	}
	object := []string{"maxProperties", "minProperties", "required", "propertyNames", "additionalProperties", "dependencies", "properties", "patternProperties"}
	if v.opts.Draft != Draft7 {
		object = append(object, "dependentRequired", "dependentSchemas")
	}
	return []group{
		{"", untyped},
		{"number", []string{"maximum", "minimum", "exclusiveMaximum", "exclusiveMinimum", "multipleOf", "format"}},
		{"string", []string{"maxLength", "minLength", "pattern", "format"}},
		{"array", array},
		{"object", object},
	}
}

var postKeywords = []string{"unevaluatedProperties", "unevaluatedItems"}

func used(s *jsonv.Object, kw string) bool {
	v, ok := s.Get(kw)
	return ok && !jsonv.IsUndefined(v)
}

func groupUsed(s *jsonv.Object, g group) bool {
	for _, kw := range g.keywords {
		if used(s, kw) {
			return true
		}
	}
	return false
}

// knownKeyword reports whether Ajv has a rule for the keyword (RULES.all): keywords with
// code, plus type, nullable, then, else and $comment. Annotation keywords (title,
// description, examples, ...) are not rules.
func (v *validator) knownKeyword(kw string) bool {
	switch kw {
	case "type", "nullable", "then", "else", "$comment", "id":
		return true
	case "unevaluatedProperties", "unevaluatedItems", "minContains", "maxContains", "$recursiveAnchor", "$dynamicAnchor":
		return v.opts.Draft != Draft7
	}
	for _, g := range v.groups() {
		for _, k := range g.keywords {
			if k == kw {
				return true
			}
		}
	}
	return false
}

// alwaysValid is Ajv's alwaysValidSchema.
func (v *validator) alwaysValid(schema any) bool {
	switch s := schema.(type) {
	case bool:
		return s
	case *jsonv.Object:
		for _, k := range s.Keys() {
			if v.knownKeyword(k) && !jsonv.IsUndefined(s.Value(k)) {
				// "type" and other keywords without code still count as rules
				return false
			}
		}
		return true
	}
	return true
}

// ---- validation ----

func (v *validator) validate(schemaV any, data any, st state) (bool, any, evaluated) {
	v.depth++
	defer func() { v.depth-- }()
	if v.depth > 512 {
		panic(errTooDeep)
	}
	var ev evaluated
	switch s := schemaV.(type) {
	case bool:
		if !s {
			v.report(st, "false schema", "boolean schema is false", nil)
			return false, data, ev
		}
		return true, data, ev
	case *jsonv.Object:
		return v.validateObject(s, data, st)
	}
	return true, data, ev
}

func (v *validator) validateObject(s *jsonv.Object, data any, st state) (bool, any, evaluated) {
	var ev evaluated
	mark := len(v.errors)
	types := schemaTypes(s)
	// coerceAndCheckDataType
	var coerceTo []string
	if v.opts.Coerce {
		for _, t := range types {
			switch t {
			case "string", "number", "integer", "boolean", "null":
				coerceTo = append(coerceTo, t)
			}
		}
	}
	checkTypes := len(types) > 0 && !(len(coerceTo) == 0 && len(types) == 1 && v.hasRulesForType(s, types[0]))
	if checkTypes && !hasAnyType(data, types) {
		if coerced, ok := coerce(data, coerceTo); ok {
			data = coerced
		} else {
			v.typeError(s, st)
		}
	}
	typeErrors := !checkTypes
	valid := true
	if used(s, "$ref") && !v.hasRulesButRef(s) {
		ok, d, e := v.keyword(s, "$ref", data, st)
		ev.merge(e)
		return ok, d, ev
	}
	for _, g := range v.groups() {
		if !groupUsed(s, g) {
			continue
		}
		if g.typ != "" {
			if !hasType(data, g.typ) {
				if len(types) == 1 && types[0] == g.typ && typeErrors {
					v.typeError(s, st)
					valid = false
				}
				continue
			}
		}
		for _, kw := range g.keywords {
			if !used(s, kw) {
				continue
			}
			if kw == "format" && g.typ == "" {
				continue
			}
			ok, d, e := v.keywordTyped(s, kw, data, st, g.typ)
			data = d
			ev.merge(e)
			if !ok {
				valid = false
			}
		}
	}
	for _, kw := range postKeywords {
		if v.opts.Draft == Draft7 || !used(s, kw) {
			continue
		}
		ok, d, e := v.keyword2(s, kw, data, st, ev)
		data = d
		ev.merge(e)
		if !ok {
			valid = false
		}
	}
	if st.createErrors {
		valid = len(v.errors) == mark
	}
	return valid, data, ev
}

func (v *validator) hasRulesForType(s *jsonv.Object, t string) bool {
	for _, g := range v.groups() {
		if g.typ == t {
			return groupUsed(s, g)
		}
	}
	return false
}

func (v *validator) hasRulesButRef(s *jsonv.Object) bool {
	for _, k := range s.Keys() {
		if k != "$ref" && v.knownKeyword(k) {
			return true
		}
	}
	return false
}

func (v *validator) typeError(s *jsonv.Object, st state) {
	v.report(st, "type", "must be "+jsonv.ToString(s.Value("type")), nil)
}

// coerce is Ajv's coerceData for coerceTypes: true.
func coerce(data any, to []string) (any, bool) {
	for _, t := range to {
		switch t {
		case "string":
			switch x := data.(type) {
			case float64, bool:
				return jsonv.ToString(x), true
			case nil:
				return "", true
			}
		case "number":
			switch x := data.(type) {
			case bool:
				return jsonv.ToNumber(x), true
			case nil:
				return 0.0, true
			case string:
				if x != "" {
					n := jsonv.StringToNumber(x)
					if n == n { // data == +data
						return n, true
					}
				}
			}
		case "integer":
			switch x := data.(type) {
			case bool:
				return jsonv.ToNumber(x), true
			case nil:
				return 0.0, true
			case string:
				if x != "" {
					n := jsonv.StringToNumber(x)
					if n == n && math.Mod(n, 1) == 0 {
						return n, true
					}
				}
			}
		case "boolean":
			switch x := data.(type) {
			case string:
				if x == "false" {
					return false, true
				}
				if x == "true" {
					return true, true
				}
			case float64:
				if x == 0 {
					return false, true
				}
				if x == 1 {
					return true, true
				}
			case nil:
				return false, true
			}
		case "null":
			switch x := data.(type) {
			case string:
				if x == "" {
					return nil, true
				}
			case float64:
				if x == 0 {
					return nil, true
				}
			case bool:
				if !x {
					return nil, true
				}
			}
		}
	}
	return data, false
}

func (v *validator) keyword(s *jsonv.Object, kw string, data any, st state) (bool, any, evaluated) {
	return v.keywordTyped(s, kw, data, st, "")
}

func (v *validator) keyword2(s *jsonv.Object, kw string, data any, st state, ev evaluated) (bool, any, evaluated) {
	var none evaluated
	switch kw {
	case "unevaluatedProperties":
		obj, ok := data.(*jsonv.Object)
		if !ok || ev.allProps {
			return true, data, none
		}
		sch := s.Value(kw)
		valid := true
		for _, key := range append([]string(nil), obj.Keys()...) {
			if ev.props[key] || jsonv.IsUndefined(obj.Value(key)) {
				continue
			}
			if sch == false {
				k := key
				v.report(st, kw, "must NOT have unevaluated properties", func(e *Error) { e.UnevaluatedProperty, e.HasUnevaluated = k, true })
				valid = false
				continue
			}
			if v.alwaysValid(sch) {
				continue
			}
			ok, d, _ := v.validate(sch, obj.Value(key), st.child(key).at(kw))
			obj.Set(key, d)
			if !ok {
				valid = false
			}
		}
		return valid, data, evaluated{allProps: true}
	case "unevaluatedItems":
		arr, ok := data.([]any)
		if !ok || ev.allItems {
			return true, data, none
		}
		sch := s.Value(kw)
		if sch == false {
			if len(arr) > ev.items {
				n := ev.items
				v.report(st, kw, "must NOT have more than "+strconv.Itoa(n)+" items", nil)
				return false, data, evaluated{allItems: true}
			}
			return true, data, evaluated{allItems: true}
		}
		valid := true
		if !v.alwaysValid(sch) {
			for i := ev.items; i < len(arr); i++ {
				ok, d, _ := v.validate(sch, arr[i], st.child(strconv.Itoa(i)).at(kw))
				arr[i] = d
				if !ok {
					valid = false
				}
			}
		}
		return valid, data, evaluated{allItems: true}
	}
	return true, data, none
}

func (v *validator) sub(schema any, data any, st state) (bool, any, evaluated) {
	return v.validate(schema, data, st)
}

func numberString(v any) string { return jsonv.ToString(v) }

func (v *validator) keywordTyped(s *jsonv.Object, kw string, data any, st state, groupType string) (bool, any, evaluated) {
	var ev evaluated
	val := s.Value(kw)
	switch kw {
	case "$ref", "$recursiveRef", "$dynamicRef":
		ref, _ := val.(string)
		target, ok := v.resolveRef(ref)
		if !ok {
			return true, data, ev
		}
		rst := st
		if strings.HasPrefix(ref, "#") {
			rst.spath = ref
		} else {
			rst = rst.at(kw)
		}
		ok, d, e := v.sub(target, data, rst)
		return ok, d, e
	case "const":
		if !jsonv.Equal(data, val) {
			v.report(st, kw, "must be equal to constant", nil)
			return false, data, ev
		}
	case "enum":
		list, _ := val.([]any)
		for _, e := range list {
			if jsonv.Equal(data, e) {
				return true, data, ev
			}
		}
		v.report(st, kw, "must be equal to one of the allowed values", func(e *Error) { e.AllowedValues, e.HasAllowedValues = list, true })
		return false, data, ev
	case "not":
		if v.alwaysValid(val) {
			v.report(st, kw, "must NOT be valid", nil)
			return false, data, ev
		}
		ok, d, _ := v.quiet(val, data, st.at(kw))
		data = d
		if ok {
			v.report(st, kw, "must NOT be valid", nil)
			return false, data, ev
		}
	case "anyOf":
		list, _ := val.([]any)
		for _, sch := range list {
			if v.alwaysValid(sch) && v.opts.Draft == Draft7 {
				return true, data, ev
			}
		}
		mark := len(v.errors)
		valid := false
		for i, sch := range list {
			ok, d, e := v.sub(sch, data, state{path: st.path, spath: st.at(kw, strconv.Itoa(i)).spath, createErrors: st.createErrors, allErrors: st.allErrors})
			data = d
			if ok {
				valid = true
				ev.merge(e)
				if v.opts.Draft == Draft7 {
					break
				}
			}
		}
		if valid {
			v.errors = v.errors[:mark]
			return true, data, ev
		}
		v.report(st, kw, "must match a schema in anyOf", nil)
		return false, data, ev
	case "oneOf":
		list, _ := val.([]any)
		mark := len(v.errors)
		valid := false
		for i, sch := range list {
			ok := true
			var e evaluated
			if !v.alwaysValid(sch) {
				var d any
				ok, d, e = v.sub(sch, data, st.at(kw, strconv.Itoa(i)))
				data = d
			}
			if i > 0 && ok && valid {
				valid = false
				break
			}
			if ok {
				valid = true
				ev.merge(e)
			}
		}
		if valid {
			v.errors = v.errors[:mark]
			return true, data, ev
		}
		v.report(st, kw, "must match exactly one schema in oneOf", nil)
		return false, data, evaluated{}
	case "allOf":
		list, _ := val.([]any)
		valid := true
		for i, sch := range list {
			if v.alwaysValid(sch) {
				continue
			}
			ok, d, e := v.sub(sch, data, st.at(kw, strconv.Itoa(i)))
			data = d
			ev.merge(e)
			if !ok {
				valid = false
			}
		}
		return valid, data, ev
	case "if":
		thenS, hasThen := s.Get("then")
		elseS, hasElse := s.Get("else")
		hasThen = hasThen && !jsonv.IsUndefined(thenS) && !v.alwaysValid(thenS)
		hasElse = hasElse && !jsonv.IsUndefined(elseS) && !v.alwaysValid(elseS)
		if !hasThen && !hasElse {
			return true, data, ev
		}
		ifOK, d, ifEv := v.quiet(val, data, st.at("if"))
		data = d
		ev.merge(ifEv)
		clause, sch := "", any(nil)
		if ifOK && hasThen {
			clause, sch = "then", thenS
		} else if !ifOK && hasElse {
			clause, sch = "else", elseS
		}
		if clause == "" {
			return true, data, ev
		}
		ok, d, e := v.sub(sch, data, st.at(clause))
		data = d
		if ok {
			ev.merge(e)
			return true, data, ev
		}
		c := clause
		v.report(st, kw, `must match "`+c+`" schema`, nil)
		return false, data, ev

	// number
	case "maximum", "minimum", "exclusiveMaximum", "exclusiveMinimum":
		n := data.(float64)
		limit, ok := val.(float64)
		if !ok {
			return true, data, ev
		}
		var fail bool
		var op string
		switch kw {
		case "maximum":
			fail, op = n > limit, "<="
		case "minimum":
			fail, op = n < limit, ">="
		case "exclusiveMaximum":
			fail, op = n >= limit, "<"
		case "exclusiveMinimum":
			fail, op = n <= limit, ">"
		}
		if fail || math.IsNaN(n) {
			v.report(st, kw, "must be "+op+" "+numberString(limit), nil)
			return false, data, ev
		}
	case "multipleOf":
		n := data.(float64)
		m, ok := val.(float64)
		if !ok {
			return true, data, ev
		}
		res := n / m
		if m == 0 || res != math.Trunc(res) || math.IsInf(res, 0) || math.IsNaN(res) {
			if m == 0 || !(res == jsParseInt(res)) {
				v.report(st, kw, "must be multiple of "+numberString(m), nil)
				return false, data, ev
			}
		}
	case "format":
		return v.format(s, val, data, st, groupType), data, ev

	// string
	case "maxLength", "minLength":
		limit, ok := val.(float64)
		if !ok {
			return true, data, ev
		}
		n := float64(utf8.RuneCountInString(data.(string)))
		if kw == "maxLength" && n > limit {
			v.report(st, kw, "must NOT have more than "+numberString(limit)+" characters", nil)
			return false, data, ev
		}
		if kw == "minLength" && n < limit {
			v.report(st, kw, "must NOT have fewer than "+numberString(limit)+" characters", nil)
			return false, data, ev
		}
	case "pattern":
		p, _ := val.(string)
		re := v.pattern(p)
		if re != nil && !re.MatchString(data.(string)) {
			v.report(st, kw, `must match pattern "`+p+`"`, nil)
			return false, data, ev
		}

	// array
	case "maxItems", "minItems":
		limit, ok := val.(float64)
		if !ok {
			return true, data, ev
		}
		n := float64(len(data.([]any)))
		if kw == "maxItems" && n > limit {
			v.report(st, kw, "must NOT have more than "+numberString(limit)+" items", nil)
			return false, data, ev
		}
		if kw == "minItems" && n < limit {
			v.report(st, kw, "must NOT have fewer than "+numberString(limit)+" items", nil)
			return false, data, ev
		}
	case "additionalItems":
		items, isTuple := s.Value("items").([]any)
		if !isTuple {
			return true, data, ev
		}
		return v.additionalItems(kw, val, items, data.([]any), st)
	case "prefixItems":
		list, _ := val.([]any)
		return v.tuple(list, data.([]any), st.at(kw))
	case "items":
		arr := data.([]any)
		if list, isTuple := val.([]any); isTuple && v.opts.Draft != Draft2020 {
			return v.tuple(list, arr, st.at(kw))
		}
		if v.opts.Draft == Draft2020 {
			if prefix, ok := s.Value("prefixItems").([]any); ok {
				if v.alwaysValid(val) {
					return true, data, evaluated{allItems: true}
				}
				ok, _, _ := v.additionalItems(kw, val, prefix, arr, st)
				return ok, data, evaluated{allItems: true}
			}
		}
		ev.allItems = true
		if v.alwaysValid(val) {
			return true, data, ev
		}
		valid := true
		for i := range arr {
			ok, d, _ := v.sub(val, arr[i], st.child(strconv.Itoa(i)).at(kw))
			arr[i] = d
			if !ok {
				valid = false
			}
		}
		return valid, data, ev
	case "contains":
		return v.contains(s, val, data.([]any), st)
	case "uniqueItems":
		if val != true {
			return true, data, ev
		}
		arr := data.([]any)
		var itemTypes []string
		if io, ok := s.Value("items").(*jsonv.Object); ok {
			itemTypes = schemaTypes(io)
		}
		optimize := len(itemTypes) > 0
		for _, t := range itemTypes {
			if t == "object" || t == "array" {
				optimize = false
			}
		}
		if optimize {
			indices := map[string]int{}
			for i := len(arr) - 1; i >= 0; i-- {
				item := arr[i]
				if !hasAnyType(item, itemTypes) {
					continue
				}
				key := jsonv.ToString(item)
				if _, isStr := item.(string); isStr && len(itemTypes) > 1 {
					key += "_"
				}
				if j, seen := indices[key]; seen {
					v.report(st, kw, fmt.Sprintf("must NOT have duplicate items (items ## %d and %d are identical)", j, i), nil)
					return false, data, ev
				}
				indices[key] = i
			}
			return true, data, ev
		}
		for i := len(arr) - 1; i > 0; i-- {
			for j := i - 1; j >= 0; j-- {
				if jsonv.Equal(arr[i], arr[j]) {
					v.report(st, kw, fmt.Sprintf("must NOT have duplicate items (items ## %d and %d are identical)", j, i), nil)
					return false, data, ev
				}
			}
		}

	// object
	case "maxProperties", "minProperties":
		limit, ok := val.(float64)
		if !ok {
			return true, data, ev
		}
		n := float64(definedCount(data.(*jsonv.Object)))
		if kw == "maxProperties" && n > limit {
			v.report(st, kw, "must NOT have more than "+numberString(limit)+" properties", nil)
			return false, data, ev
		}
		if kw == "minProperties" && n < limit {
			v.report(st, kw, "must NOT have fewer than "+numberString(limit)+" properties", nil)
			return false, data, ev
		}
	case "required":
		list, _ := val.([]any)
		obj := data.(*jsonv.Object)
		valid := true
		for _, p := range list {
			name := jsonv.ToString(p)
			if jsonv.IsUndefined(obj.Value(name)) {
				v.report(st, kw, "must have required property '"+name+"'", nil)
				valid = false
				if !st.allErrors {
					break
				}
			}
		}
		return valid, data, ev
	case "propertyNames":
		if v.alwaysValid(val) {
			return true, data, ev
		}
		obj := data.(*jsonv.Object)
		valid := true
		for _, key := range obj.Keys() {
			mark := len(v.errors)
			ok, _, _ := v.sub(val, key, st.at(kw))
			for i := mark; i < len(v.errors); i++ {
				v.errors[i].PropertyName, v.errors[i].HasPropertyName = key, true
			}
			if !ok {
				v.report(st, kw, "property name must be valid", nil)
				valid = false
			}
		}
		return valid, data, ev
	case "additionalProperties":
		return v.additionalProperties(s, val, data.(*jsonv.Object), st)
	case "dependencies", "dependentRequired", "dependentSchemas":
		return v.dependencies(kw, val, data.(*jsonv.Object), st)
	case "properties":
		props, _ := val.(*jsonv.Object)
		obj := data.(*jsonv.Object)
		valid := true
		ev.props = map[string]bool{}
		for _, p := range props.Keys() {
			ev.props[p] = true
		}
		for _, p := range props.Keys() {
			sch := props.Value(p)
			if v.alwaysValid(sch) {
				continue
			}
			pv := obj.Value(p)
			if jsonv.IsUndefined(pv) {
				continue
			}
			ok, d, _ := v.sub(sch, pv, st.child(p).at(kw, p))
			obj.Set(p, d)
			if !ok {
				valid = false
			}
		}
		return valid, data, ev
	case "patternProperties":
		pats, _ := val.(*jsonv.Object)
		obj := data.(*jsonv.Object)
		valid := true
		ev.props = map[string]bool{}
		for _, pat := range pats.Keys() {
			re := v.pattern(pat)
			if re == nil {
				continue
			}
			sch := pats.Value(pat)
			for _, key := range append([]string(nil), obj.Keys()...) {
				if !re.MatchString(key) {
					continue
				}
				ev.props[key] = true
				if v.alwaysValid(sch) {
					continue
				}
				ok, d, _ := v.sub(sch, obj.Value(key), st.child(key).at(kw, pat))
				obj.Set(key, d)
				if !ok {
					valid = false
				}
			}
		}
		return valid, data, ev
	}
	return true, data, ev
}

// jsParseInt is parseInt(String(x)) for the multipleOf check.
func jsParseInt(x float64) float64 {
	s := jsonv.NumberString(x)
	end := 0
	if end < len(s) && (s[end] == '-' || s[end] == '+') {
		end++
	}
	start := end
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	if end == start {
		return math.NaN()
	}
	f, _ := strconv.ParseFloat(s[:end], 64)
	return f
}

func definedCount(o *jsonv.Object) int {
	n := 0
	for _, k := range o.Keys() {
		if !jsonv.IsUndefined(o.Value(k)) {
			n++
		}
	}
	return n
}

// quiet validates without creating errors (createErrors: false, allErrors: false).
func (v *validator) quiet(schema, data any, st state) (bool, any, evaluated) {
	mark := len(v.errors)
	_, d, e := v.validate(schema, data, state{path: st.path, spath: st.spath, createErrors: true, allErrors: false})
	ok := len(v.errors) == mark
	v.errors = v.errors[:mark]
	return ok, d, e
}

func (v *validator) tuple(list []any, arr []any, st state) (bool, any, evaluated) {
	valid := true
	for i, sch := range list {
		if v.alwaysValid(sch) {
			continue
		}
		if len(arr) > i {
			ok, d, _ := v.sub(sch, arr[i], st.child(strconv.Itoa(i)).at(strconv.Itoa(i)))
			arr[i] = d
			if !ok {
				valid = false
			}
		}
	}
	return valid, arr, evaluated{items: len(list)}
}

func (v *validator) additionalItems(kw string, sch any, items []any, arr []any, st state) (bool, any, evaluated) {
	ev := evaluated{allItems: true}
	if sch == false {
		if len(arr) > len(items) {
			v.report(st, kw, "must NOT have more than "+strconv.Itoa(len(items))+" items", nil)
			return false, arr, ev
		}
		return true, arr, ev
	}
	if _, isObj := sch.(*jsonv.Object); !isObj || v.alwaysValid(sch) {
		return true, arr, ev
	}
	valid := true
	for i := len(items); i < len(arr); i++ {
		ok, d, _ := v.sub(sch, arr[i], st.child(strconv.Itoa(i)).at(kw))
		arr[i] = d
		if !ok {
			valid = false
		}
	}
	return valid, arr, ev
}

func (v *validator) contains(s *jsonv.Object, sch any, arr []any, st state) (bool, any, evaluated) {
	min := 1.0
	var max *float64
	if v.opts.Draft != Draft7 {
		if m, ok := s.Value("minContains").(float64); ok {
			min = m
		}
		if m, ok := s.Value("maxContains").(float64); ok {
			max = &m
		}
	}
	msg := "must contain at least " + numberString(min) + " valid item(s)"
	if max != nil {
		msg = "must contain at least " + numberString(min) + " and no more than " + numberString(*max) + " valid item(s)"
	}
	ev := evaluated{allItems: true}
	if max == nil && min == 0 {
		return true, arr, evaluated{}
	}
	if max != nil && min > *max {
		v.report(st, "contains", msg, nil)
		return false, arr, evaluated{}
	}
	if v.alwaysValid(sch) {
		n := float64(len(arr))
		if n >= min && (max == nil || n <= *max) {
			return true, arr, evaluated{}
		}
		v.report(st, "contains", msg, nil)
		return false, arr, evaluated{}
	}
	mark := len(v.errors)
	valid := false
	count := 0.0
	if min == 0 {
		valid = true
	}
	for i := range arr {
		ok, d, _ := v.sub(sch, arr[i], st.child(strconv.Itoa(i)).at("contains"))
		arr[i] = d
		if !ok {
			continue
		}
		if max == nil && min == 1 {
			valid = true
			break
		}
		count++
		if max == nil {
			if count >= min {
				valid = true
				break
			}
		} else {
			if count > *max {
				valid = false
				break
			}
			if count >= min {
				valid = true
			}
		}
	}
	if valid {
		v.errors = v.errors[:mark]
		return true, arr, ev
	}
	v.report(st, "contains", msg, nil)
	return false, arr, ev
}

func (v *validator) additionalProperties(s *jsonv.Object, sch any, obj *jsonv.Object, st state) (bool, any, evaluated) {
	ev := evaluated{allProps: true}
	if v.alwaysValid(sch) {
		return true, obj, ev
	}
	props, _ := s.Value("properties").(*jsonv.Object)
	pats, _ := s.Value("patternProperties").(*jsonv.Object)
	valid := true
	for _, key := range append([]string(nil), obj.Keys()...) {
		if props.Has(key) {
			continue
		}
		matched := false
		for _, p := range pats.Keys() {
			if re := v.pattern(p); re != nil && re.MatchString(key) {
				matched = true
			}
		}
		if matched {
			continue
		}
		if sch == false {
			k := key
			v.report(st, "additionalProperties", "must NOT have additional properties", func(e *Error) { e.AdditionalProperty, e.HasAdditional = k, true })
			valid = false
			if !st.allErrors {
				break
			}
			continue
		}
		if _, isObj := sch.(*jsonv.Object); isObj {
			ok, d, _ := v.sub(sch, obj.Value(key), st.child(key).at("additionalProperties"))
			obj.Set(key, d)
			if !ok {
				valid = false
			}
		}
	}
	return valid, obj, ev
}

func (v *validator) dependencies(kw string, val any, obj *jsonv.Object, st state) (bool, any, evaluated) {
	var ev evaluated
	deps, _ := val.(*jsonv.Object)
	valid := true
	// property dependencies first, then schema dependencies
	if kw != "dependentSchemas" {
		for _, prop := range deps.Keys() {
			list, isArr := deps.Value(prop).([]any)
			if !isArr || len(list) == 0 {
				continue
			}
			if jsonv.IsUndefined(obj.Value(prop)) {
				continue
			}
			names := make([]string, len(list))
			for i, d := range list {
				names[i] = jsonv.ToString(d)
			}
			word := "property"
			if len(list) != 1 {
				word = "properties"
			}
			for _, d := range names {
				if jsonv.IsUndefined(obj.Value(d)) {
					v.report(st, kw, "must have "+word+" "+strings.Join(names, ", ")+" when property "+prop+" is present", nil)
					valid = false
				}
			}
		}
	}
	if kw != "dependentRequired" {
		for _, prop := range deps.Keys() {
			sch := deps.Value(prop)
			if _, isArr := sch.([]any); isArr {
				continue
			}
			if v.alwaysValid(sch) || jsonv.IsUndefined(obj.Value(prop)) {
				continue
			}
			ok, _, e := v.sub(sch, obj, st.at(kw, prop))
			ev.merge(e)
			if !ok {
				valid = false
			}
		}
	}
	return valid, obj, ev
}

// resolveRef resolves a local reference against the root.
func (v *validator) resolveRef(ref string) (any, bool) {
	if ref == "#" || ref == "" {
		return v.root, true
	}
	if !strings.HasPrefix(ref, "#/") {
		return nil, false
	}
	cur := v.root
	for _, seg := range strings.Split(ref[2:], "/") {
		if u, err := unescapeURI(seg); err == nil {
			seg = u
		}
		seg = strings.ReplaceAll(strings.ReplaceAll(seg, "~1", "/"), "~0", "~")
		switch x := cur.(type) {
		case *jsonv.Object:
			next, ok := x.Get(seg)
			if !ok {
				return nil, false
			}
			cur = next
		case []any:
			i, err := strconv.Atoi(seg)
			if err != nil || i < 0 || i >= len(x) {
				return nil, false
			}
			cur = x[i]
		default:
			return nil, false
		}
	}
	return cur, true
}

func unescapeURI(s string) (string, error) {
	if !strings.Contains(s, "%") {
		return s, nil
	}
	var b []byte
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			n, err := strconv.ParseUint(s[i+1:i+3], 16, 8)
			if err != nil {
				return "", err
			}
			b = append(b, byte(n))
			i += 2
			continue
		}
		b = append(b, s[i])
	}
	return string(b), nil
}

// ---- schema checks (what makes Ajv refuse to compile) ----

func (v *validator) check(schema any, depth int, seen map[any]bool) error {
	if depth > 200 {
		return nil
	}
	s, ok := schema.(*jsonv.Object)
	if !ok {
		return nil
	}
	if seen[s] {
		return nil
	}
	seen[s] = true
	switch t := s.Value("type").(type) {
	case string:
		if !jsonTypes[t] {
			return ErrCompile
		}
	case []any:
		for _, e := range t {
			if str, ok := e.(string); !ok || !jsonTypes[str] {
				return ErrCompile
			}
		}
	case jsonv.Undefined:
		if n, ok := s.Get("nullable"); ok && !jsonv.IsUndefined(n) {
			return ErrCompile
		}
	default:
		return ErrCompile
	}
	if enum, ok := s.Get("enum"); ok && !jsonv.IsUndefined(enum) {
		list, isArr := enum.([]any)
		if !isArr || len(list) == 0 {
			return ErrCompile
		}
	}
	for _, kw := range []string{"maximum", "minimum", "exclusiveMaximum", "exclusiveMinimum", "multipleOf", "maxLength", "minLength", "maxItems", "minItems", "maxProperties", "minProperties"} {
		if x, ok := s.Get(kw); ok && !jsonv.IsUndefined(x) {
			if _, num := x.(float64); !num {
				return ErrCompile
			}
		}
	}
	if p, ok := s.Get("pattern"); ok && !jsonv.IsUndefined(p) {
		if _, isStr := p.(string); !isStr {
			return ErrCompile
		}
	}
	if r, ok := s.Get("required"); ok && !jsonv.IsUndefined(r) {
		if _, isArr := r.([]any); !isArr {
			return ErrCompile
		}
	}
	if ref, ok := s.Value("$ref").(string); ok {
		target, found := v.resolveRef(ref)
		if !found {
			return ErrCompile
		}
		if err := v.check(target, depth+1, seen); err != nil {
			return err
		}
	}
	for _, kw := range []string{"not", "if", "then", "else", "additionalProperties", "additionalItems", "contains", "propertyNames", "items", "unevaluatedProperties", "unevaluatedItems"} {
		if err := v.check(s.Value(kw), depth+1, seen); err != nil {
			return err
		}
	}
	for _, kw := range []string{"allOf", "anyOf", "oneOf", "items", "prefixItems"} {
		if list, ok := s.Value(kw).([]any); ok {
			for _, e := range list {
				if err := v.check(e, depth+1, seen); err != nil {
					return err
				}
			}
		}
	}
	if s.Has("id") {
		return ErrCompile // Ajv 8: keyword "id" is not supported, use "$id"
	}
	for _, kw := range []string{"properties", "patternProperties", "dependencies", "dependentSchemas"} {
		o, _ := s.Value(kw).(*jsonv.Object)
		for _, k := range o.Keys() {
			if kw == "patternProperties" && v.pattern(k) == nil && !v.unsupportedPattern(k) {
				return ErrCompile
			}
			if err := v.check(o.Value(k), depth+1, seen); err != nil {
				return err
			}
		}
	}
	if p, ok := s.Value("pattern").(string); ok && v.pattern(p) == nil && !v.unsupportedPattern(p) {
		return ErrCompile
	}
	return nil
}
