package mock

// Ports of MSW's tests in test/protocols/http/response.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestMSWResponseBodies(t *testing.T) {
	n := defineTestNetwork(t, []Handler{
		Get("http://localhost/json", func(c *Context) *Response { return JSON(map[string]string{"firstName": "John"}) }),
		Get("http://localhost/number", func(c *Context) *Response { return JSON(123) }),
		Get("http://localhost/text", func(c *Context) *Response { return Text("hello world") }),
		Get("http://localhost/html", func(c *Context) *Response {
			return HTML("\n<p class=\"user\" id=\"abc-123\">\n  Jane Doe\n</p>")
		}),
		Get("http://localhost/xml", func(c *Context) *Response {
			return XML("\n<user>\n  <id>abc-123</id>\n  <firstName>John</firstName>\n  <lastName>Maverick</lastName>\n</user>")
		}),
	}, ListenOptions{})
	get := func(path string, wantType, wantLength, wantBody string) {
		t.Helper()
		r := n.fetch("GET", path, nil)
		body := readBody(t, r)
		if wantType != "" && r.Header.Get("Content-Type") != wantType {
			t.Errorf("%s: Content-Type %q, want %q", path, r.Header.Get("Content-Type"), wantType)
		}
		if wantLength != "" && r.Header.Get("Content-Length") != wantLength {
			t.Errorf("%s: Content-Length %q, want %q", path, r.Header.Get("Content-Length"), wantLength)
		}
		if wantBody != "" && body != wantBody {
			t.Errorf("%s: body %q, want %q", path, body, wantBody)
		}
	}
	const jsonFile = "test/protocols/http/response/body-json.node.test.ts > "
	n.mswTest(jsonFile+"responds with a JSON response body", func() {
		get("http://localhost/json", "application/json", "", `{"firstName":"John"}`)
	})
	n.mswTest(jsonFile+"responds with a single number JSON response body", func() {
		get("http://localhost/number", "application/json", "", "123")
	})
	n.mswTest(jsonFile+`implicitly sets "Content-Length" header on the mocked response`, func() {
		get("http://localhost/json", "", "20", "")
	})
	n.mswTest(jsonFile+`implicitly sets "Content-Length" to 0 if the mocked response body is empty`, func() {
		n.srv.Use(Get("http://localhost/json", func(c *Context) *Response { return JSON(json.RawMessage(nil)) }))
		get("http://localhost/json", "", "0", "")
	})
	n.mswTest(jsonFile+`respects custom "Content-Length" mocked response header`, func() {
		n.srv.Use(Get("http://localhost/json", func(c *Context) *Response {
			return JSON(map[string]string{"firstName": "John"}, Init{Header: http.Header{"Content-Length": {"32"}}})
		}))
		get("http://localhost/json", "", "32", "")
	})

	const textFile = "test/protocols/http/response/body-text.node.test.ts > "
	n.mswTest(textFile+"responds with a text response body", func() {
		get("http://localhost/text", "text/plain", "", "hello world")
	})
	n.mswTest(textFile+`implicitly sets "Content-Length" header on a text response`, func() {
		get("http://localhost/text", "", "11", "")
	})
	n.mswTest(textFile+`implicitly sets "Content-Length" header to 0 on empty text response`, func() {
		n.srv.Use(Get("http://localhost/text", func(c *Context) *Response { return Text("") }))
		get("http://localhost/text", "", "0", "")
	})
	n.mswTest(textFile+`respects custom "Content-Length" mocked response header`, func() {
		n.srv.Use(Get("http://localhost/text", func(c *Context) *Response {
			return Text("hello-world", Init{Header: http.Header{"Content-Length": {"32"}}})
		}))
		get("http://localhost/text", "", "32", "")
	})
	n.mswTest("test/protocols/http/response/body-html.node.test.ts > responds with an HTML response body", func() {
		get("http://localhost/html", "text/html", "", "\n<p class=\"user\" id=\"abc-123\">\n  Jane Doe\n</p>")
	})
	n.mswTest("test/protocols/http/response/body-xml.node.test.ts > responds with an XML response body", func() {
		get("http://localhost/xml", "text/xml", "", "\n<user>\n  <id>abc-123</id>\n  <firstName>John</firstName>\n  <lastName>Maverick</lastName>\n</user>")
	})
}

func TestMSWResponseBinary(t *testing.T) {
	image, err := os.ReadFile(filepath.Join("testdata", "msw", "image.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	n := defineTestNetwork(t, []Handler{
		Get("http://test.mswjs.io/image", func(c *Context) *Response {
			return Bytes(image, Init{Header: http.Header{
				"Content-Type":   {"image/jpeg"},
				"Content-Length": {strconv.Itoa(len(image))},
			}})
		}),
	}, ListenOptions{})
	for _, name := range []string{"returns given buffer in the mocked response", "returns given blob in the mocked response"} {
		n.mswTest("test/protocols/http/response/body-binary.node.test.ts > "+name, func() {
			r := n.fetch("GET", "http://test.mswjs.io/image", nil)
			if body := readBody(t, r); body != string(image) || r.Header.Get("Content-Type") != "image/jpeg" {
				t.Errorf("%d bytes, %s", len(body), r.Header.Get("Content-Type"))
			}
		})
	}
}

func TestMSWResponseCookies(t *testing.T) {
	n := defineTestNetwork(t, nil, ListenOptions{})
	const file = "test/protocols/http/response/response-cookies.node.test.ts > "
	n.mswTest(file+"supports mocking a response cookie", func() {
		n.srv.Use(Get("*/resource", func(c *Context) *Response {
			return NewResponse(nil, Init{Header: http.Header{"Set-Cookie": {"a=1"}}})
		}))
		if got := n.fetch("GET", "http://localhost/resource", nil).Header.Get("Set-Cookie"); got != "a=1" {
			t.Error(got)
		}
	})
	n.mswTest(file+"supports mocking multiple response cookies", func() {
		n.srv.Use(Get("*/resource", func(c *Context) *Response {
			return NewResponse(nil, Init{Header: http.Header{"Set-Cookie": {"a=1", "b=2"}}})
		}))
		if got := n.fetch("GET", "http://localhost/resource", nil).Header.Values("Set-Cookie"); len(got) != 2 {
			t.Error(got)
		}
	})
	n.mswTest(file+"returns response cookies for a different domain", func() {
		cookie := "sessionId=abc-123; Domain=example.com; Path=/"
		n.srv.Use(Get("http://localhost/resource", func(c *Context) *Response {
			return NewResponse(nil, Init{Header: http.Header{"Set-Cookie": {cookie}}})
		}))
		if got := n.fetch("GET", "http://localhost/resource", nil).Header.Values("Set-Cookie"); len(got) != 1 || got[0] != cookie {
			t.Error(got)
		}
	})
}

func TestMSWResponseError(t *testing.T) {
	n := defineTestNetwork(t, nil, ListenOptions{})
	n.mswTest(`test/protocols/http/response/response-error.node.test.ts > responds with a mocked error response using "Response.error" shorthand`, func() {
		n.srv.Use(Get("https://api.example.com/resource", func(c *Context) *Response { return NetworkError() }))
		if err := n.fetchErr("GET", "https://api.example.com/resource", nil); err == nil {
			t.Error("expected a network error")
		}
	})
}

func TestMSWThrowResponse(t *testing.T) {
	n := defineTestNetwork(t, nil, ListenOptions{})
	const file = "test/protocols/http/response/throw-response.node.test.ts > "
	expect := func(path string, status int, contentType, body string) {
		t.Helper()
		r := n.fetch("GET", path, nil)
		got := readBody(t, r)
		if r.StatusCode != status || got != body || (contentType != "" && r.Header.Get("Content-Type") != contentType) {
			t.Errorf("%s: %d %q %q", path, r.StatusCode, r.Header.Get("Content-Type"), got)
		}
	}
	n.mswTest(file+"supports throwing a plain Response in a response resolver", func() {
		n.srv.Use(Get("https://example.com/", func(c *Context) *Response { panic(FetchResponse("hello world")) }))
		expect("https://example.com", 200, "", "hello world")
	})
	n.mswTest(file+"supports throwing an HttpResponse instance in a response resolver", func() {
		n.srv.Use(Get("https://example.com/", func(c *Context) *Response { panic(Text("hello world")) }))
		expect("https://example.com", 200, "text/plain", "hello world")
	})
	n.mswTest(file+"supports throwing an error response in a response resolver", func() {
		n.srv.Use(Get("https://example.com/", func(c *Context) *Response { panic(Text("not found", Init{Status: 400})) }))
		expect("https://example.com", 400, "text/plain", "not found")
	})
	n.mswTest(file+"supports throwing a network error in a response resolver", func() {
		n.srv.Use(Get("https://example.com/", func(c *Context) *Response { panic(NetworkError()) }))
		if err := n.fetchErr("GET", "https://example.com", nil); err == nil {
			t.Error("expected a network error")
		}
	})
	n.mswTest(file+"supports middleware-style responses", func() {
		n.srv.Use(Get("https://example.com/", func(c *Context) *Response {
			if !c.Request.URL.Query().Has("id") {
				panic(Text("must have id", Init{Status: 400}))
			}
			return Text("ok")
		}))
		expect("https://example.com/?id=1", 200, "text/plain", "ok")
		expect("https://example.com/", 400, "text/plain", "must have id")
	})
}
