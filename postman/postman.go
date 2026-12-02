// Package postman works with Postman collections (v2.0 and v2.1): it reads and writes them,
// converts OpenAPI and Swagger documents to collections the way Postman's own import does,
// and mocks a collection's saved examples the way a Postman mock server does.
//
//   - FromOpenAPI is a port of openapi-to-postmanv2 6.4.5 (the converter behind Postman's
//     OpenAPI import), checked against its recordings: OpenAPI 3.0/3.1/3.2 and Swagger 2.0
//     give the same collection, byte for byte.
//   - Parse and Collection.JSON read and write collections through a port of
//     postman-collection 5.3.1, Postman's Collection SDK.
//   - NewMock answers requests from a collection's examples: in ModePostman with the
//     matching algorithm Postman documents for its mock servers (x-mock-response-name,
//     -id and -code, URL, query, header and body matching, wildcard and dynamic variables,
//     template helpers), or in ModePrism as `prism mock` mocks a collection.
//
// A mock of an OpenAPI document or a preset becomes a collection with FromOpenAPI.
package postman

import (
	"errors"
	"fmt"
	"math/rand"
	"regexp"
	"strings"
	"time"

	"mock/internal/jsf"
	"mock/internal/jsonv"
	"mock/postman/internal/o2p"
	"mock/postman/internal/sdk"
)

// SchemaV21 is the schema URL of collections in the v2.1.0 format.
const SchemaV21 = "https://schema.getpostman.com/json/collection/v2.1.0/collection.json"

// Collection is a Postman collection.
type Collection struct {
	doc *jsonv.Object // as read (or as the converter wrote it)
}

// Parse reads a collection (v2.0 or v2.1 JSON). It also accepts the {"collection": {...}}
// wrapper the Postman API returns.
func Parse(data []byte) (*Collection, error) {
	v, err := jsonv.Parse(string(data))
	if err != nil {
		return nil, fmt.Errorf("postman: %w", err)
	}
	obj, ok := v.(*jsonv.Object)
	if !ok {
		return nil, errors.New("postman: a collection is a JSON object")
	}
	if inner, ok := obj.Value("collection").(*jsonv.Object); ok && !obj.Has("item") {
		obj = inner
	}
	info, _ := obj.Value("info").(*jsonv.Object)
	if info == nil || !obj.Has("item") {
		return nil, errors.New("postman: not a collection (v2.0 or v2.1): it needs info and item")
	}
	if schema, _ := info.Value("schema").(string); schema != "" && !strings.Contains(schema, "/collection/v2") {
		return nil, fmt.Errorf("postman: unsupported collection schema %s (want v2.0 or v2.1)", schema)
	}
	return &Collection{doc: obj}, nil
}

// normalized is the collection as the Collection SDK reads it, the way Postman's mock
// service converts examples: new Collection(def).toJSON().
func (c *Collection) normalized() *jsonv.Object {
	out, _ := sdk.NewCollection(jsonv.DeepCopy(c.doc)).ToJSON().(*jsonv.Object)
	return out
}

// JSON returns the collection as compact JSON.
func (c *Collection) JSON() []byte {
	s, _ := jsonv.Stringify(c.doc)
	return []byte(s)
}

// Indent returns the collection as JSON indented with indent ("\t" is how Postman exports
// collections).
func (c *Collection) Indent(indent string) []byte {
	s, _ := jsonv.StringifyIndent(c.doc, indent)
	return []byte(s)
}

// MarshalJSON implements json.Marshaler.
func (c *Collection) MarshalJSON() ([]byte, error) { return c.JSON(), nil }

// Name is the collection's name (info.name).
func (c *Collection) Name() string {
	info, _ := c.doc.Value("info").(*jsonv.Object)
	if info == nil {
		return ""
	}
	name, _ := info.Value("name").(string)
	return name
}

// Variables are the collection's variables (key → value), in their order, disabled ones
// left out.
func (c *Collection) Variables() []Variable {
	return collectionVariables(c.doc)
}

// Variable is a collection or environment variable.
type Variable struct {
	Key   string
	Value string
}

func collectionVariables(doc *jsonv.Object) []Variable {
	list, _ := doc.Value("variable").([]any)
	var out []Variable
	for _, e := range list {
		o, ok := e.(*jsonv.Object)
		if !ok || jsonv.Truthy(o.Value("disabled")) {
			continue
		}
		key := jsonv.ToString(o.Value("key"))
		if key == "" || jsonv.IsUndefined(o.Value("key")) {
			key = jsonv.ToString(o.Value("id"))
		}
		val := o.Value("value")
		s := ""
		if !jsonv.Nullish(val) {
			s = jsonv.ToString(val)
		}
		out = append(out, Variable{Key: key, Value: s})
	}
	return out
}

// ConvertOptions are openapi-to-postmanv2's options. The zero value is its defaults.
type ConvertOptions struct {
	// FolderStrategy groups requests into folders by "Paths" (default) or "Tags".
	FolderStrategy string
	// NestedFolderHierarchy nests tag folders by their parent tags (OpenAPI 3.2).
	NestedFolderHierarchy bool
	// RequestNameSource names requests by "Fallback" (summary, then operationId, then URL;
	// default) or "URL".
	RequestNameSource string
	// IndentCharacter indents generated bodies with "Space" (default) or "Tab".
	IndentCharacter string
	// ParametersResolution fills parameters and bodies from the "Schema" (default) or
	// from "Example"s.
	ParametersResolution string
	// PreferredRequestBodyType picks the request body among several media types:
	// "first-listed" (default), "x-www-form-urlencoded", "form-data" or "raw".
	PreferredRequestBodyType string
	// StackLimit is how deep schemas are resolved (default 10).
	StackLimit int

	DisableOptionalParameters   bool // optional parameters are added disabled
	KeepImplicitHeaders         bool // keep Content-Type, Accept and Authorization headers
	IncludeWebhooks             bool // add a folder for the document's webhooks
	ExcludeDeprecated           bool // leave out deprecated operations and parameters
	AlwaysInheritAuthentication bool // requests inherit the collection's auth
	ExcludeAuthInfoInExample    bool // no auth details in examples

	// Seed makes the conversion repeat from run to run: the generated values and the
	// collection's IDs. Without it they are random, as in Postman.
	Seed string
	// Now is the time generated dates are relative to (zero: the clock).
	Now time.Time
}

func (o ConvertOptions) o2p() (o2p.Options, error) {
	out := o2p.DefaultOptions()
	pick := func(name, value string, allowed ...string) (string, error) {
		if value == "" {
			return "", nil
		}
		for _, a := range allowed {
			if strings.EqualFold(value, a) {
				return a, nil
			}
		}
		return "", fmt.Errorf("postman: %s must be one of %s, not %q", name, strings.Join(allowed, ", "), value)
	}
	var err error
	set := func(dst *string, name, value string, allowed ...string) {
		if err != nil {
			return
		}
		var v string
		if v, err = pick(name, value, allowed...); err == nil && v != "" {
			*dst = v
		}
	}
	set(&out.FolderStrategy, "FolderStrategy", o.FolderStrategy, "paths", "tags")
	set(&out.RequestNameSource, "RequestNameSource", o.RequestNameSource, "fallback", "url")
	set(&out.ParametersResolution, "ParametersResolution", o.ParametersResolution, "schema", "example")
	set(&out.PreferredRequestBodyType, "PreferredRequestBodyType", o.PreferredRequestBodyType,
		"first-listed", "x-www-form-urlencoded", "form-data", "raw")
	indent := ""
	set(&indent, "IndentCharacter", o.IndentCharacter, "space", "tab")
	if err != nil {
		return out, err
	}
	if indent == "tab" {
		out.IndentCharacter = "\t"
	}
	if o.StackLimit > 0 {
		out.StackLimit = o.StackLimit
	}
	out.NestedFolderHierarchy = o.NestedFolderHierarchy
	out.EnableOptionalParameters = !o.DisableOptionalParameters
	out.KeepImplicitHeaders = o.KeepImplicitHeaders
	out.IncludeWebhooks = o.IncludeWebhooks
	out.IncludeDeprecated = !o.ExcludeDeprecated
	out.AlwaysInheritAuthentication = o.AlwaysInheritAuthentication
	out.IncludeAuthInfoInExample = !o.ExcludeAuthInfoInExample
	if o.Seed != "" {
		out.Random = jsf.SeedRandom(o.Seed)
	}
	if !o.Now.IsZero() {
		ms := float64(o.Now.UnixMilli())
		out.Now = func() float64 { return ms }
	}
	return out, nil
}

// ConvertError is a document openapi-to-postmanv2 rejects, with its message.
type ConvertError struct{ Message string }

func (e *ConvertError) Error() string { return "postman: " + e.Message }

// FromOpenAPI converts an OpenAPI 3.0/3.1/3.2 or Swagger 2.0 document (JSON or YAML) to a
// collection, as Postman imports it.
func FromOpenAPI(document []byte, opts ConvertOptions) (*Collection, error) {
	o, err := opts.o2p()
	if err != nil {
		return nil, err
	}
	doc, err := o2p.Convert(string(document), o)
	if err != nil {
		var ce *o2p.Error
		if errors.As(err, &ce) {
			return nil, &ConvertError{Message: ce.Message}
		}
		return nil, fmt.Errorf("postman: %w", err)
	}
	if opts.Seed != "" {
		reseedIDs(doc, opts.Seed)
	}
	return &Collection{doc: doc}, nil
}

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// reseedIDs replaces the random UUIDs the SDK gave the collection (ids, _postman_id) with
// ones drawn from the seed, in document order; an ID used twice keeps one replacement.
func reseedIDs(doc *jsonv.Object, seed string) {
	random := jsf.SeedRandom("ids " + seed)
	r := rand.New(rand.NewSource(int64(random() * (1 << 53))))
	seen := map[string]string{}
	newID := func(old string) string {
		if id, ok := seen[old]; ok {
			return id
		}
		var b [16]byte
		_, _ = r.Read(b[:])
		b[6] = b[6]&0x0f | 0x40
		b[8] = b[8]&0x3f | 0x80
		id := fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
		seen[old] = id
		return id
	}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case *jsonv.Object:
			for _, k := range x.Keys() {
				val := x.Value(k)
				if s, ok := val.(string); ok && (k == "id" || k == "_postman_id") && uuidRe.MatchString(s) {
					x.Set(k, newID(s))
					continue
				}
				walk(val)
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(doc)
}

// ParseEnvironment reads a Postman environment export ({"name": ..., "values": [{"key",
// "value", "enabled"}]}): its enabled variables.
func ParseEnvironment(data []byte) (map[string]string, error) {
	v, err := jsonv.Parse(string(data))
	if err != nil {
		return nil, fmt.Errorf("postman: environment: %w", err)
	}
	obj, ok := v.(*jsonv.Object)
	if !ok {
		return nil, errors.New("postman: an environment is a JSON object")
	}
	if inner, ok := obj.Value("environment").(*jsonv.Object); ok && !obj.Has("values") {
		obj = inner
	}
	values, ok := obj.Value("values").([]any)
	if !ok {
		return nil, errors.New("postman: not an environment: it needs values")
	}
	out := map[string]string{}
	for _, e := range values {
		o, ok := e.(*jsonv.Object)
		if !ok || o.Value("enabled") == false {
			continue
		}
		out[jsonv.ToString(o.Value("key"))] = valueString(o.Value("value"))
	}
	return out, nil
}
