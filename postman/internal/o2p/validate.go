package o2p

import (
	"net/url"
	"strings"

	"mock/internal/ajv"
	"mock/internal/jsonv"
	"mock/postman/internal/jsrt"
)

// lib/ajValidation/ajvValidation.js and the helpers it uses from
// lib/common/schemaUtilsCommon.js.

var ignoredKeywords = []string{"propertyNames", "const", "additionalItems", "dependencies"}

func isPmVariable(v any) bool {
	s, ok := v.(string)
	return ok && strings.HasPrefix(s, "{{") && strings.HasSuffix(s, "}}")
}

type validateOptions struct {
	ignoreUnresolvedVariables bool
	parametersResolution      string
}

// validateSchema is validateSchema(schema, value, options): the remaining errors. When Ajv
// does not compile the schema there are none (validateSchemaAJV swallows the error and the
// errors of a missing validate function are an empty list). The second result is false
// only for the draft-04 validator, which is not ported (its result is then unknown).
func validateSchema(schema *jsonv.Object, value any, opts validateOptions) ([]ajv.Error, bool) {
	draft := ajv.Draft7
	if local, ok := schema.Value("$schema").(string); ok && local != "" {
		switch local {
		case "https://json-schema.org/draft/2019-09/schema":
			draft = ajv.Draft2019
		case "https://json-schema.org/draft/2020-12/schema":
			// Ajv2019 has no 2020-12 meta-schema: compiling fails
			return nil, true
		case "http://json-schema.org/draft-04/schema#", "http://json-schema.org/draft-06/schema#", "http://json-schema.org/draft-07/schema#":
			// draft-04 goes to the Ajv 6 validator, the others add a meta-schema Ajv already
			// has (which throws)
			if local != "http://json-schema.org/draft-04/schema#" {
				return nil, true
			}
		default:
			return nil, true
		}
	}
	errs, _, err := ajv.Validate(schema, value, ajv.Options{Draft: draft, AjvFormats: true, MetaSchema: true, JSRegexp: true})
	if err != nil {
		return nil, true
	}
	var filtered []ajv.Error
	for _, e := range errs {
		dataPath := formatDataPath(e.InstancePath)
		dataPath = strings.TrimPrefix(dataPath, ".")
		if e.Keyword == "pattern" && e.HasPropertyName {
			continue
		}
		if jsrt.IncludesString(ignoredKeywords, e.Keyword) {
			continue
		}
		if opts.ignoreUnresolvedVariables {
			var at any = value
			if dataPath != "" {
				at = jsrt.Get(value, dataPath)
			}
			if isPmVariable(at) {
				continue
			}
		}
		if e.Keyword == "type" || e.Keyword == "format" ||
			((e.Keyword == "minLength" || e.Keyword == "maxLength") && opts.parametersResolution == "schema") {
			schemaDataPath := formatDataPath(formatSchemaPathToDataPath(e.SchemaPath))
			var schemaToUse any = schema
			if schemaDataPath != "" {
				schemaToUse = jsrt.Get(schema, schemaDataPath)
			}
			var valueToValidate any = value
			if dataPath != "" {
				valueToValidate = jsrt.Get(value, dataPath)
			}
			if isTypeValue(valueToValidate, schemaToUse) {
				continue
			}
		}
		filtered = append(filtered, e)
	}
	filtered = filterCompositeSchemaErrors(schema, filtered)
	return filtered, true
}

func filterCompositeSchemaErrors(schema *jsonv.Object, errs []ajv.Error) []ajv.Error {
	for _, kw := range []string{"anyOf", "oneOf"} {
		var composite []ajv.Error
		for _, e := range errs {
			if e.Keyword == kw && strings.HasSuffix(e.SchemaPath, kw) {
				composite = append(composite, e)
			}
		}
		for _, c := range composite {
			p := c.SchemaPath
			schemaDataPath := formatDataPath(formatSchemaPathToDataPath(p))
			var schemaToUse any = schema
			if schemaDataPath != "" {
				schemaToUse = jsrt.Get(schema, schemaDataPath)
			}
			list, ok := schemaToUse.([]any)
			if !ok {
				continue
			}
			valid := false
			for i := range list {
				prefix := p + "/" + jsonv.NumberString(float64(i))
				invalid := false
				for _, e := range errs {
					if strings.HasPrefix(e.SchemaPath, prefix) {
						invalid = true
						break
					}
				}
				if !invalid {
					valid = true
					break
				}
			}
			if valid {
				var kept []ajv.Error
				for _, e := range errs {
					if !strings.HasPrefix(e.SchemaPath, p) {
						kept = append(kept, e)
					}
				}
				errs = kept
			}
		}
	}
	return errs
}

// formatDataPath is schemaUtilsCommon.formatDataPath.
func formatDataPath(dataPath string) string {
	initialDot := strings.HasPrefix(dataPath, "/")
	decoded, err := url.PathUnescape(dataPath)
	if err != nil {
		decoded = dataPath
	}
	parts := strings.Split(decoded, "/")
	var b strings.Builder
	for i, el := range parts {
		switch {
		case el != "" && isNumeric(el):
			b.WriteString("[" + el + "]")
		case el == "" || el[0] == '.':
			b.WriteString(el)
		case i == 0 && !initialDot:
			b.WriteString(el)
		default:
			b.WriteString("." + el)
		}
	}
	return b.String()
}

// isNumeric is !isNaN(value) for a string.
func isNumeric(s string) bool {
	f := jsonv.StringToNumber(s)
	return f == f
}

// formatSchemaPathToDataPath is formatSchemaPathFromAJVErrorToConvertToDataPath.
func formatSchemaPathToDataPath(schemaPath string) string {
	result := schemaPath
	if strings.HasPrefix(result, "#") {
		if len(result) >= 2 {
			result = result[2:]
		} else {
			result = ""
		}
	}
	for _, kw := range []string{"type", "format", "maxLength", "minLength"} {
		parts := strings.Split(result, "/")
		if parts[len(parts)-1] == kw {
			parts = parts[:len(parts)-1]
		}
		result = strings.Join(parts, "/")
	}
	return result
}

// typesMap is schemaUtilsCommon.typesMap.
var typesMap = map[string]map[string]string{
	"integer": {"int32": "<integer>", "int64": "<long>"},
	"number":  {"float": "<float>", "double": "<double>"},
	"string":  {"byte": "<byte>", "binary": "<binary>", "date": "<date>", "date-time": "<dateTime>", "password": "<password>"},
}

var typesMapScalar = map[string]string{"boolean": "<boolean>", "array": "<array>", "object": "<object>"}

func typesMapHas(t string) bool {
	_, a := typesMap[t]
	_, b := typesMapScalar[t]
	return a || b
}

// typesMapGet is typesMap[type][format] (undefined for the scalar entries, whose string
// has no such property unless the format is an index).
func typesMapGet(t, format string) (string, bool) {
	if m, ok := typesMap[t]; ok {
		v, ok := m[format]
		return v, ok
	}
	if s, ok := typesMapScalar[t]; ok {
		if v := jsrt.Prop(s, format); !jsrt.IsUndef(v) {
			return jsrt.ToString(v), true
		}
	}
	return "", false
}

func compareType(value any, t any) bool {
	return jsrt.StrictEqual(value, "<"+jsrt.ToString(t)+">")
}

// isTypeValue is schemaUtilsCommon.isTypeValue.
func isTypeValue(value any, schemaV any) bool {
	schema, ok := jsrt.Obj(schemaV)
	if !ok {
		if !jsrt.IsObject(schemaV) {
			return false
		}
		return false
	}
	if schema.Has("type") && schema.Has("default") {
		if jsrt.StrictEqual(value, schema.Value("default")) {
			return true
		}
	}
	if schema.Has("type") && !schema.Has("format") {
		if types, ok := schema.Value("type").([]any); ok {
			for _, t := range types {
				if compareType(value, t) {
					return true
				}
			}
			return false
		}
		return compareType(value, schema.Value("type"))
	}
	if schema.Has("type") && schema.Has("format") {
		return checkValueTypesAndFormat(value, schema.Value("type"), schema.Value("format"))
	}
	return false
}

func checkValueTypesAndFormat(value any, types any, format any) bool {
	list, ok := types.([]any)
	if !ok {
		list = []any{types}
	}
	var notInMap []any
	formatStr := jsrt.ToString(format)
	for _, t := range list {
		ts := jsrt.ToString(t)
		var def any = jsrt.Undefined
		if typesMapHas(ts) {
			if v, ok := typesMapGet(ts, formatStr); ok {
				def = v
			}
			if !jsrt.Truthy(def) && jsrt.Truthy(format) {
				def = "<" + formatStr + ">"
			}
		} else {
			notInMap = append(notInMap, t)
		}
		if jsrt.StrictEqual(def, value) {
			return true
		}
	}
	for _, t := range notInMap {
		def := "<" + jsrt.ToString(t)
		if jsrt.Truthy(format) {
			def += "-" + formatStr
		}
		def += ">"
		if jsrt.StrictEqual(def, value) {
			return true
		}
	}
	return false
}
