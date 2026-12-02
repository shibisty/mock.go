package openapi

import (
	"mock/internal/jsonv"
)

// Operation is one HTTP operation of a document, normalized the way @stoplight/http-spec
// normalizes OpenAPI 2, OpenAPI 3 and Postman collections for Prism.
type Operation struct {
	Method      string // lower case
	Path        string // path template, e.g. /pets/{id}
	OperationID string
	Deprecated  bool
	Responses   []*Response
	Request     Request
	// Security lists the alternative security requirements; each requirement is a list of
	// schemes that must all be satisfied. Nil means no security.
	Security [][]*SecurityScheme
	Servers  []*Server

	// root is the dereferenced document; circular $refs left in schemas point into it.
	root any
}

// Response is one response of an operation.
type Response struct {
	Code        string // "200", "2XX", "default", ...
	Description string
	Headers     []*Param
	Contents    []*Content
}

// Content is one media type of a request body or a response.
type Content struct {
	MediaType string
	Schema    *jsonv.Object // nil when the media type has no schema
	Examples  []*Example
	Encodings []*Encoding
}

// Example is a named example. External examples (externalValue) carry no value.
type Example struct {
	Key      string
	Value    any // jsonv value; Undefined when the example has no value
	External bool
}

// Encoding is an encoding of a form body property.
type Encoding struct {
	Property      string
	Style         string
	Explode       *bool
	AllowReserved *bool
	MediaType     string
}

// Param is a parameter (path, query, header, cookie) or a response header.
type Param struct {
	Name            string
	Style           string
	Explode         *bool
	Required        bool
	Deprecated      bool
	AllowEmptyValue *bool
	AllowReserved   *bool
	Schema          *jsonv.Object
	Examples        []*Example
}

// Request is what an operation accepts.
type Request struct {
	Body    *RequestBody
	Headers []*Param
	Query   []*Param
	Cookie  []*Param
	Path    []*Param
}

// RequestBody is an operation's request body.
type RequestBody struct {
	Required bool
	Contents []*Content
}

// Server is a server an operation is served from.
type Server struct {
	URL       string
	Variables map[string]*ServerVariable
}

// ServerVariable is a variable of a server URL template.
type ServerVariable struct {
	Default string
	Enum    []string
}

// SecurityScheme is one scheme of a security requirement.
type SecurityScheme struct {
	Key    string
	Type   string // apiKey, http, oauth2, openIdConnect, mutualTLS
	Scheme string // for http: basic, bearer, digest, ...
	In     string // for apiKey: query, header, cookie
	Name   string // for apiKey
}

// HTTP parameter styles.
const (
	styleUnspecified    = "unspecified"
	styleSimple         = "simple"
	styleMatrix         = "matrix"
	styleLabel          = "label"
	styleForm           = "form"
	styleCommaDelimited = "commaDelimited"
	styleSpaceDelimited = "spaceDelimited"
	stylePipeDelimited  = "pipeDelimited"
	styleDeepObject     = "deepObject"
	styleTabDelimited   = "tabDelimited"
)

func boolPtr(v any) *bool {
	b, ok := v.(bool)
	if !ok {
		return nil
	}
	return &b
}

func str(o *jsonv.Object, k string) (string, bool) {
	s, ok := o.Value(k).(string)
	return s, ok
}

func obj(v any) *jsonv.Object {
	o, _ := v.(*jsonv.Object)
	return o
}

// entries is http-spec's utils.entries: the properties of a plain object, none otherwise.
func entries(v any) []jsonv.Pair {
	o, ok := v.(*jsonv.Object)
	if !ok {
		return nil
	}
	return o.Entries()
}
