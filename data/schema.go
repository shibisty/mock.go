package data

import (
	"encoding/json"
	"fmt"
	"strings"

	"mock/internal/ajv"
	"mock/internal/jsonv"
)

// Schema validates the values of records, as a Standard Schema does: Validate returns the
// output value (which may differ from the input: defaults, transforms, stripped keys) or
// an error listing the issues.
//
// Values are in the package's value model: nil, bool, float64, string, []any and *Object.
type Schema interface {
	Validate(value any) (any, error)
}

// SchemaFunc is a Schema implemented by a function.
type SchemaFunc func(value any) (any, error)

// Validate calls f.
func (f SchemaFunc) Validate(value any) (any, error) { return f(value) }

// Issue is a schema validation issue.
type Issue struct {
	Message string
	Path    []any
}

// ValidationError lists the issues of a failed validation.
type ValidationError struct{ Issues []Issue }

func (e *ValidationError) Error() string {
	parts := make([]string, len(e.Issues))
	for i, is := range e.Issues {
		if len(is.Path) > 0 {
			parts[i] = pathString(is.Path) + ": " + is.Message
		} else {
			parts[i] = is.Message
		}
	}
	return strings.Join(parts, "; ")
}

// AnySchema accepts any value as it is.
var AnySchema Schema = SchemaFunc(func(v any) (any, error) { return v, nil })

// JSONSchema validates values against a JSON Schema (draft-07, 2019-09 or 2020-12, by
// "$schema"), with Ajv's semantics. The schema is a JSON string, []byte, json.RawMessage,
// map or *Object.
func JSONSchema(schema any) (Schema, error) {
	var doc any
	switch x := schema.(type) {
	case string:
		v, err := jsonv.Parse(x)
		if err != nil {
			return nil, err
		}
		doc = v
	case []byte:
		v, err := jsonv.Parse(string(x))
		if err != nil {
			return nil, err
		}
		doc = v
	case json.RawMessage:
		v, err := jsonv.Parse(string(x))
		if err != nil {
			return nil, err
		}
		doc = v
	default:
		doc = normalize(schema)
	}
	draft := ajv.Draft7
	if o, ok := doc.(*Object); ok {
		if s, ok := o.Value("$schema").(string); ok {
			draft = ajv.DraftOf(s)
		}
	}
	if _, _, err := ajv.Validate(doc, nil, ajv.Options{Draft: draft}); err != nil {
		return nil, fmt.Errorf("data: %w", err)
	}
	return SchemaFunc(func(v any) (any, error) {
		value := jsonv.DeepCopy(v)
		errs, out, err := ajv.Validate(doc, value, ajv.Options{Draft: draft})
		if err != nil {
			return nil, err
		}
		if len(errs) > 0 {
			issues := make([]Issue, len(errs))
			for i, e := range errs {
				issues[i] = Issue{Message: e.Message, Path: pointerPath(e.InstancePath)}
			}
			return nil, &ValidationError{Issues: issues}
		}
		return out, nil
	}), nil
}

func pointerPath(p string) []any {
	if p == "" {
		return nil
	}
	parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
	out := make([]any, len(parts))
	for i, s := range parts {
		s = strings.ReplaceAll(strings.ReplaceAll(s, "~1", "/"), "~0", "~")
		out[i] = s
	}
	return out
}
