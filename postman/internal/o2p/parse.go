package o2p

import (
	"regexp"
	"strconv"
	"strings"

	"mock/internal/jsonv"
	"mock/postman/internal/jsrt"
)

// lib/common/versionUtils.js, lib/parse.js and the input validations.

func versionRe(key, version string) *regexp.Regexp {
	return regexp.MustCompile(key + `['|"]?\s*:\s*[\]?['|"]?` + strings.ReplaceAll(version, ".", "."))
}

var (
	re30 = versionRe("openapi", "3.0")
	re31 = versionRe("openapi", "3.1")
	re32 = versionRe("openapi", "3.2")
	re20 = versionRe("swagger", "2.0")
)

// specVersion is getSpecVersion for a string input.
func specVersion(data string) string {
	switch {
	case re30.MatchString(data):
		return "3.0"
	case re31.MatchString(data):
		return "3.1"
	case re32.MatchString(data):
		return "3.2"
	case re20.MatchString(data):
		return "2.0"
	}
	return "3.0"
}

// concrete is the version's schemaUtils module (the parts the conversion uses).
type concrete struct {
	version string // "3.0.x", "3.1.x", "3.2.x" or "2.0"
}

func concreteFor(v string) concrete {
	switch v {
	case "3.0":
		return concrete{"3.0.x"}
	case "2.0":
		return concrete{"2.0"}
	case "3.2":
		return concrete{"3.2.x"}
	}
	return concrete{"3.1.x"}
}

func (c concrete) is30() bool { return c.version == "3.0.x" || c.version == "2.0" }

// compareTypes is concreteUtils.compareTypes.
func (c concrete) compareTypes(current any, want string) bool {
	if c.is30() {
		return current == want
	}
	if list, ok := current.([]any); ok {
		for _, t := range list {
			if t == want {
				return true
			}
		}
		return false
	}
	return current == want
}

// isBinaryContentType is concreteUtils.isBinaryContentType.
func (c concrete) isBinaryContentType(bodyType string, content *jsonv.Object) bool {
	if c.is30() {
		if bodyType == "" {
			return false
		}
		schema := jsrt.GetPath(content, bodyType, "schema")
		return !jsrt.IsEmpty(schema) && jsrt.Prop(schema, "type") == "string" && jsrt.Prop(schema, "format") == "binary"
	}
	return len(jsrt.Keys(content.Value(bodyType))) == 0 && bodyType == "application/octet-stream"
}

// requiredData is concreteUtils.getRequiredData.
func (c concrete) requiredData(spec *jsonv.Object) *jsonv.Object {
	o := jsonv.NewObject()
	if c.is30() {
		o.Set("info", spec.Value("info"))
		if comps := spec.Value("components"); jsrt.Truthy(comps) {
			o.Set("components", comps)
		} else {
			o.Set("components", []any{})
		}
		o.Set("paths", spec.Value("paths"))
		return o
	}
	or := func(k string) any {
		if v := spec.Value(k); jsrt.Truthy(v) {
			return v
		}
		return jsonv.NewObject()
	}
	o.Set("info", spec.Value("info"))
	o.Set("paths", or("paths"))
	o.Set("components", or("components"))
	o.Set("webhooks", or("webhooks"))
	return o
}

// Error is a conversion failure: the specification is invalid or cannot be converted.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

// parseSpec is concreteUtils.parseSpec(json, options): the specification object or the
// reason it is invalid.
func (c concrete) parseSpec(text string, opts *Options) (any, *Error) {
	obj, err := getOasObject(text)
	if err != nil {
		return nil, err
	}
	return c.validateSpec(obj, opts)
}

func getOasObject(text string) (any, *Error) {
	v, yerr := loadYAML(text)
	if yerr == nil {
		if _, isStr := v.(string); isStr || jsrt.TypeOf(v) != "object" {
			yerr = errNotObject
		}
	}
	if yerr == nil {
		return v, nil
	}
	parsed, jerr := jsonv.Parse(text)
	if jerr == nil {
		return parsed, nil
	}
	reason := "Invalid format. Input must be in YAML or JSON format."
	if strings.HasPrefix(text, "{") {
		reason += " Specification is not a valid JSON. SyntaxError: " + jerr.Error()
	} else if strings.HasPrefix(text, "openapi:") {
		reason += " Specification is not a valid YAML. " + yerr.Error()
	}
	return nil, &Error{reason}
}

var errNotObject = &Error{""}

func (c concrete) validateSpec(spec any, opts *Options) (any, *Error) {
	if jsrt.IsNil(spec) {
		return nil, &Error{"The Specification is null or undefined"}
	}
	get := func(k string) any { return jsrt.Prop(spec, k) }
	if c.version == "2.0" {
		if get("swagger") != "2.0" {
			return nil, &Error{`The value of "swagger" field must be 2.0`}
		}
		if !jsrt.Truthy(get("info")) {
			return nil, &Error{`The Swagger specification must have an "info" field`}
		}
		if !(jsrt.Truthy(jsrt.Get(spec, "info.title")) && jsrt.Truthy(jsrt.Get(spec, "info.version"))) {
			return nil, &Error{"Title, and version fields are required for the Info Object"}
		}
		if !jsrt.Truthy(get("paths")) {
			return nil, &Error{`The Swagger specification must have a "paths" field`}
		}
		return spec, nil
	}
	if jsrt.IsNil(get("openapi")) {
		return nil, &Error{"Specification must contain a semantic version number of the OAS specification"}
	}
	if c.is30() {
		if jsrt.IsNil(get("paths")) {
			return nil, &Error{"Specification must contain Paths Object for the available operational paths"}
		}
	}
	if jsrt.IsNil(get("info")) {
		return nil, &Error{"Specification must contain an Info Object for the meta-data of the API"}
	}
	if !jsrt.Has(get("info"), "$ref") {
		if jsrt.IsNil(jsrt.Get(spec, "info.title")) {
			return nil, &Error{"Specification must contain a title in order to generate a collection"}
		}
		if jsrt.IsNil(jsrt.Get(spec, "info.version")) {
			return nil, &Error{"Specification must contain a semantic version number of the API in the Info Object"}
		}
	}
	if !c.is30() {
		if jsrt.IsNil(get("paths")) && !opts.IncludeWebhooks {
			return nil, &Error{"Specification must contain Paths Object for the available operational paths"}
		}
		if opts.IncludeWebhooks && jsrt.IsNil(get("paths")) && jsrt.IsNil(get("webhooks")) && jsrt.IsNil(get("components")) {
			return nil, &Error{"Specification must contain either Paths, Webhooks or Components sections"}
		}
	}
	return spec, nil
}

// validatePaths is lib/common/pathsValidation.js.
func validatePaths(spec any) *Error {
	paths := jsrt.Prop(spec, "paths")
	if jsrt.IsNil(paths) {
		return nil
	}
	po, ok := paths.(*jsonv.Object)
	if !ok {
		return &Error{`Specification "paths" must be an object`}
	}
	var keys []string
	for _, k := range po.Keys() {
		if !strings.HasPrefix(k, "x-") {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	for _, k := range keys {
		if strings.HasPrefix(k, "/") {
			return nil
		}
	}
	return &Error{"Specification must contain at least one valid path"}
}

// isOpenAPI32 is oas32Utils.isOpenApi32(spec).
func isOpenAPI32(spec any) bool {
	v := jsrt.Prop(spec, "openapi")
	s, ok := v.(string)
	if !ok {
		return false
	}
	return s == "3.2" || strings.HasPrefix(s, "3.2.")
}

func itoa(i int) string { return strconv.Itoa(i) }
