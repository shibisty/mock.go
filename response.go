package mock

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/textproto"
	"net/url"
	"sort"
	"strings"
	"sync"
)

// Response is a mocked HTTP response: MSW's HttpResponse. Build one with NewResponse,
// Text, JSON, XML, HTML, Bytes, FormDataResponse, NetworkError or Passthrough.
type Response struct {
	Status     int
	StatusText string
	Header     http.Header
	// Body is nil for a response without a body.
	Body []byte
	// Stream, when set, is the body instead of Body (a streamed response).
	Stream io.Reader
	// Type is "default", or "error" for a network error (NetworkError).
	Type string

	// defaultContentType marks a Content-Type set by a shortcut (Text, JSON, ...) rather
	// than by the caller (kDefaultContentType).
	defaultContentType bool
	// settle runs the resolver's Finalize callbacks once the body has been read.
	settle *settler
}

// settler runs callbacks once, when a response body is settled (read to the end, closed,
// or never delivered).
type settler struct {
	once  sync.Once
	done  chan struct{}
	funcs []func()
}

func newSettler() *settler { return &settler{done: make(chan struct{})} }

func (s *settler) fire() {
	if s == nil {
		return
	}
	s.once.Do(func() {
		close(s.done)
		for _, f := range s.funcs {
			f()
		}
	})
}

// Init configures a response, like the init argument of new HttpResponse(body, init).
type Init struct {
	// Status defaults to 200.
	Status int
	// StatusText defaults to the standard text of the status ("OK", "Not Found", ...).
	StatusText string
	// Header holds response headers; names are case-insensitive.
	Header http.Header
	// Type sets the response type (MSW allows mocking it).
	Type string
}

type normalizedInit struct {
	status     int
	statusText string
	header     http.Header
	typ        string
}

// normalizeResponseInit (core/utils/response-decorators.ts).
func normalizeResponseInit(init []Init) normalizedInit {
	var in Init
	if len(init) > 0 {
		in = init[0]
	}
	n := normalizedInit{status: in.Status, statusText: in.StatusText, typ: in.Type, header: http.Header{}}
	if n.status == 0 {
		n.status = 200
	}
	if n.statusText == "" {
		n.statusText = statusMessages[n.status]
	}
	for k, vs := range in.Header {
		key := textproto.CanonicalMIMEHeaderKey(k)
		for _, v := range vs {
			n.header[key] = append(n.header[key], trimHTTPWhitespace(v))
		}
	}
	return n
}

func trimHTTPWhitespace(s string) string { return strings.Trim(s, " \t\r\n") }

// hasHeader is Headers.has(name).
func hasHeader(h http.Header, name string) bool {
	_, ok := h[textproto.CanonicalMIMEHeaderKey(name)]
	return ok
}

// statusesWithoutBody cannot carry a body (FetchResponse.STATUS_CODES_WITHOUT_BODY).
var statusesWithoutBody = map[int]bool{101: true, 103: true, 204: true, 205: true, 304: true}

// FormData is a multipart/form-data body, like the FormData class.
type FormData struct {
	fields []formField
}

type formField struct {
	name, value string
	file        *formFile
}

type formFile struct {
	name, contentType string
	data              []byte
}

// Append adds a text field.
func (f *FormData) Append(name, value string) {
	f.fields = append(f.fields, formField{name: name, value: value})
}

// AppendFile adds a file field. contentType defaults to application/octet-stream.
func (f *FormData) AppendFile(name, filename, contentType string, data []byte) {
	f.fields = append(f.fields, formField{name: name, file: &formFile{name: filename, contentType: contentType, data: data}})
}

// newFormDataBoundary makes a boundary in undici's format.
func newFormDataBoundary() string {
	n, _ := rand.Int(rand.Reader, big.NewInt(1e11))
	return fmt.Sprintf("----formdata-undici-0%011d", n.Int64())
}

// escapeFormName escapes a field name or file name as undici does.
func escapeFormName(s string) string {
	return strings.NewReplacer("\n", "%0A", "\r", "%0D", `"`, "%22").Replace(s)
}

// encode serializes the form the way undici does.
func (f *FormData) encode(boundary string) []byte {
	var b bytes.Buffer
	for _, field := range f.fields {
		b.WriteString("--" + boundary + "\r\n")
		b.WriteString(`Content-Disposition: form-data; name="` + escapeFormName(field.name) + `"`)
		if field.file == nil {
			b.WriteString("\r\n\r\n")
			// Line breaks become CRLF (undici normalizes lone CR and LF).
			v := strings.ReplaceAll(field.value, "\r\n", "\n")
			v = strings.ReplaceAll(v, "\r", "\n")
			b.WriteString(strings.ReplaceAll(v, "\n", "\r\n"))
			b.WriteString("\r\n")
			continue
		}
		ct := field.file.contentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		b.WriteString(`; filename="` + escapeFormName(field.file.name) + `"` + "\r\n")
		b.WriteString("Content-Type: " + ct + "\r\n\r\n")
		b.Write(field.file.data)
		b.WriteString("\r\n")
	}
	b.WriteString("--" + boundary + "--\r\n")
	return b.Bytes()
}

// NewResponse creates a response, like new HttpResponse(body, init). body is nil, a
// string, []byte, url.Values, *FormData or an io.Reader (streamed). Without an explicit
// Content-Type, strings get "text/plain;charset=UTF-8", url.Values
// "application/x-www-form-urlencoded;charset=UTF-8" and forms "multipart/form-data".
func NewResponse(body any, init ...Init) *Response {
	n := normalizeResponseInit(init)
	return newResponse(body, n)
}

// FetchResponse creates a response like the standard Response constructor
// (new Response(body, init)): unlike NewResponse, the status text has no default.
func FetchResponse(body any, init ...Init) *Response {
	n := normalizeResponseInit(init)
	if len(init) == 0 || init[0].StatusText == "" {
		n.statusText = ""
	}
	return newResponse(body, n)
}

func newResponse(body any, n normalizedInit) *Response {
	r := &Response{Status: n.status, StatusText: n.statusText, Header: n.header, Type: "default"}
	if n.typ != "" {
		r.Type = n.typ
	}
	if statusesWithoutBody[n.status] {
		body = nil
	}
	defaultType := ""
	switch b := body.(type) {
	case nil:
	case string:
		r.Body = []byte(b)
		defaultType = "text/plain;charset=UTF-8"
	case []byte:
		r.Body = append([]byte{}, b...)
	case url.Values:
		r.Body = []byte(b.Encode())
		defaultType = "application/x-www-form-urlencoded;charset=UTF-8"
	case *FormData:
		boundary := newFormDataBoundary()
		r.Body = b.encode(boundary)
		defaultType = "multipart/form-data; boundary=" + boundary
	case io.Reader:
		r.Stream = b
	default:
		panic(fmt.Sprintf("mock: unsupported response body type %T", body))
	}
	if defaultType != "" && !hasHeader(r.Header, "Content-Type") {
		r.Header.Set("Content-Type", defaultType)
	}
	return r
}

// shortcut implements the shared part of HttpResponse.text/json/xml/html/arrayBuffer.
func shortcut(body any, contentType string, contentLength func(normalizedInit) (string, bool), init []Init) *Response {
	n := normalizeResponseInit(init)
	explicit := hasHeader(n.header, "Content-Type")
	if !explicit {
		n.header.Set("Content-Type", contentType)
	}
	if contentLength != nil && !hasHeader(n.header, "Content-Length") {
		if v, ok := contentLength(n); ok {
			n.header.Set("Content-Length", v)
		}
	}
	r := newResponse(body, n)
	r.defaultContentType = !explicit
	return r
}

// textBody is the body of Text, XML and HTML.
func textBody(s string) any { return s }

// Text creates a text/plain response (HttpResponse.text).
func Text(body string, init ...Init) *Response {
	return shortcut(textBody(body), "text/plain", func(normalizedInit) (string, bool) {
		return fmt.Sprint(len(body)), true
	}, init)
}

// JSON creates an application/json response (HttpResponse.json). body is encoded like
// JSON.stringify: without HTML escaping; json.RawMessage is used as it is, and an empty
// json.RawMessage means no body (HttpResponse.json() without arguments).
func JSON(body any, init ...Init) *Response {
	text, err := jsonStringify(body)
	if err != nil {
		panic(fmt.Sprintf("mock: JSON: %v", err))
	}
	var b any = text
	if text == "" {
		b = nil
	}
	return shortcut(b, "application/json", func(normalizedInit) (string, bool) {
		return fmt.Sprint(len(text)), true
	}, init)
}

func jsonStringify(v any) (string, error) {
	if raw, ok := v.(json.RawMessage); ok {
		return string(raw), nil
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(b.String(), "\n"), nil
}

// XML creates a text/xml response (HttpResponse.xml).
func XML(body string, init ...Init) *Response { return shortcut(textBody(body), "text/xml", nil, init) }

// HTML creates a text/html response (HttpResponse.html).
func HTML(body string, init ...Init) *Response {
	return shortcut(textBody(body), "text/html", nil, init)
}

// Bytes creates an application/octet-stream response (HttpResponse.arrayBuffer).
func Bytes(body []byte, init ...Init) *Response {
	if body == nil {
		body = []byte{}
	}
	return shortcut(body, "application/octet-stream", func(normalizedInit) (string, bool) {
		return fmt.Sprint(len(body)), true
	}, init)
}

// FormDataResponse creates a multipart/form-data response (HttpResponse.formData).
func FormDataResponse(form *FormData, init ...Init) *Response {
	if form == nil {
		form = &FormData{}
	}
	return NewResponse(form, init...)
}

// NetworkError creates a response that fails the request with a network error
// (HttpResponse.error()): the client gets an error instead of a response.
func NetworkError() *Response {
	return &Response{Status: 0, Header: http.Header{}, Type: "error"}
}

const (
	intentionHeader      = "X-Msw-Intention"
	intentionPassthrough = "passthrough"
)

// Passthrough tells the server to perform the request as is, against the real network
// (passthrough()).
func Passthrough() *Response {
	return &Response{
		Status:     302,
		StatusText: "Passthrough",
		Header:     http.Header{intentionHeader: {intentionPassthrough}},
		Type:       "default",
	}
}

func isPassthroughResponse(r *Response) bool {
	return r.Status == 302 && r.Header.Get(intentionHeader) == intentionPassthrough
}

// isNetworkError reports a response that should fail the request.
func (r *Response) isNetworkError() bool { return r.Type == "error" }

// clone copies a response; a streamed body is shared.
func (r *Response) clone() *Response {
	c := *r
	c.Header = r.Header.Clone()
	if r.Body != nil {
		c.Body = append([]byte{}, r.Body...)
	}
	return &c
}

// fetchHeaderEntries lists headers the way Headers.entries() does: lower-case names in
// sorted order, values of one name joined with ", " (each Set-Cookie separately).
func fetchHeaderEntries(h http.Header) [][2]string {
	names := make([]string, 0, len(h))
	for k := range h {
		names = append(names, strings.ToLower(k))
	}
	sort.Strings(names)
	var out [][2]string
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		var values []string
		for k, vs := range h {
			if strings.EqualFold(k, name) {
				values = append(values, vs...)
			}
		}
		if name == "set-cookie" {
			for _, v := range values {
				out = append(out, [2]string{name, v})
			}
			continue
		}
		out = append(out, [2]string{name, strings.Join(values, ", ")})
	}
	return out
}
