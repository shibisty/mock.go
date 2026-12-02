package mock

// Ports of MSW's tests in test/protocols/http. Each subtest names the MSW test it ports;
// its request life cycle is compared with the recording of that test.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

func decodeJSON(t *testing.T, r *http.Response) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(readBody(t, r)), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestMSWHTTPBasic(t *testing.T) {
	n := defineTestNetwork(t, []Handler{
		Get("https://example.com/users/:username", func(c *Context) *Response {
			return JSON(map[string]any{"name": "John Maverick", "originalUsername": c.Param("username")})
		}),
	})
	n.mswTest("test/protocols/http/basic.test.ts > mocks response to a GET request", func() {
		r := n.fetch("GET", "https://example.com/users/octocat", nil)
		if got := readBody(t, r); r.StatusCode != 200 || got != `{"name":"John Maverick","originalUsername":"octocat"}` {
			t.Errorf("%d %s", r.StatusCode, got)
		}
	})
	n.mswTest("test/protocols/http/204-response.test.ts > handles a 204 status response without Response instance exceptions", func() {
		if r := n.fetch("GET", "/empty-posts", nil); r.StatusCode != 204 {
			t.Errorf("status %d", r.StatusCode)
		}
	})
}

func TestMSWHTTPParams(t *testing.T) {
	n := defineTestNetwork(t, []Handler{
		Get("https://api.github.com/users/:username/messages/:messageId", func(c *Context) *Response {
			return JSON(struct {
				Username  string `json:"username"`
				MessageID string `json:"messageId"`
			}{c.Param("username"), c.Param("messageId")})
		}),
	})
	n.mswTest("test/protocols/http/params.test.ts > parses request URL parameters", func() {
		r := n.fetch("GET", "https://api.github.com/users/octocat/messages/abc-123", nil)
		if got := readBody(t, r); got != `{"username":"octocat","messageId":"abc-123"}` {
			t.Errorf("%s", got)
		}
	})
}

func TestMSWHTTPQuery(t *testing.T) {
	n := defineTestNetwork(t, []Handler{
		Get("https://test.mswjs.io/api/books", func(c *Context) *Response {
			return JSON(map[string]string{"bookId": c.Request.URL.Query().Get("id")})
		}),
		Post("https://test.mswjs.io/products", func(c *Context) *Response {
			return JSON(map[string][]string{"productIds": c.Request.URL.Query()["id"]})
		}),
	})
	n.mswTest("test/protocols/http/query.test.ts > retrieves a single request URL query parameter", func() {
		if got := readBody(t, n.fetch("GET", "https://test.mswjs.io/api/books?id=abc-123", nil)); got != `{"bookId":"abc-123"}` {
			t.Error(got)
		}
	})
	n.mswTest("test/protocols/http/query.test.ts > retrieves multiple request URL query parameters", func() {
		if got := readBody(t, n.fetch("POST", "https://test.mswjs.io/products?id=1&id=2&id=3", nil)); got != `{"productIds":["1","2","3"]}` {
			t.Error(got)
		}
	})
}

func TestMSWHTTPStatus(t *testing.T) {
	n := defineTestNetwork(t, []Handler{
		Get("*/posts", func(c *Context) *Response { return Text("", Init{Status: 403}) }),
		Get("*/user", func(c *Context) *Response {
			return Text("", Init{Status: 401, StatusText: "Custom text"})
		}),
	})
	n.mswTest("test/protocols/http/status.test.ts > sets given status code on the mocked response", func() {
		r := n.fetch("GET", "/posts", nil)
		if r.StatusCode != 403 || r.Status != "403 Forbidden" {
			t.Error(r.Status)
		}
	})
	n.mswTest("test/protocols/http/status.test.ts > supports custom status text on the mocked response", func() {
		r := n.fetch("GET", "/user", nil)
		if r.StatusCode != 401 || r.Status != "401 Custom text" {
			t.Error(r.Status)
		}
	})
}

func TestMSWHTTPMethod(t *testing.T) {
	n := defineTestNetwork(t, []Handler{
		Post("*/user", func(c *Context) *Response { return JSON(map[string]bool{"mocked": true}) }),
	})
	n.mswTest("test/protocols/http/request/matching/method.test.ts > sends a mocked response to a matching method and url", func() {
		if got := readBody(t, n.fetch("POST", "/method/user", nil)); got != `{"mocked":true}` {
			t.Error(got)
		}
	})
	n.mswTest("test/protocols/http/request/matching/method.test.ts > sends original response to a non-matching request", func() {
		r := n.fetch("GET", "/method/user", nil)
		if got := readBody(t, r); r.StatusCode != 200 || r.Header.Get("X-Powered-By") != "Express" || !strings.Contains(got, `"uses":"original"`) {
			t.Error(r.StatusCode, got)
		}
	})
}

// forwardRequestBody is body.test.ts's resolver: it echoes the request body.
func forwardRequestBody(c *Context) *Response {
	b, _ := io.ReadAll(c.Request.Body)
	var value any = string(b)
	if c.Request.Header.Get("Content-Type") == "application/json" && len(b) > 0 {
		_ = json.Unmarshal(b, &value)
	}
	return JSON(map[string]any{"value": value})
}

func TestMSWHTTPBody(t *testing.T) {
	n := defineTestNetwork(t, []Handler{
		Get("*/resource", forwardRequestBody),
		Post("*/resource", forwardRequestBody),
	})
	n.mswTest("test/protocols/http/body.test.ts > handles a GET request without a body", func() {
		if got := readBody(t, n.fetch("GET", "/resource", nil)); got != `{"value":""}` {
			t.Error(got)
		}
	})
	n.mswTest("test/protocols/http/body.test.ts > handles a POST request with an explicit empty body", func() {
		if got := readBody(t, n.fetch("POST", "/resource", strings.NewReader(""))); got != `{"value":""}` {
			t.Error(got)
		}
	})
	n.mswTest("test/protocols/http/body.test.ts > handles a POST request with a textual body", func() {
		if got := readBody(t, n.fetch("POST", "/resource", strings.NewReader("text-body"))); got != `{"value":"text-body"}` {
			t.Error(got)
		}
	})
	n.mswTest(`test/protocols/http/body.test.ts > handles a POST request with a JSON body and "Content-Type: application/json" header`, func() {
		r := n.fetch("POST", "/resource", strings.NewReader(`{"firstName":"John"}`), "Content-Type", "application/json")
		if got := readBody(t, r); got != `{"value":{"firstName":"John"}}` {
			t.Error(got)
		}
	})
}

func TestMSWHTTPCustomPredicate(t *testing.T) {
	n := defineTestNetwork(t, nil)
	predicate := Predicate(func(r *http.Request, _ map[string]string) (bool, Params) {
		b, _ := io.ReadAll(r.Body)
		return string(b) == "hello world", nil
	})
	echo := func(c *Context) *Response {
		b, _ := io.ReadAll(c.Request.Body)
		return FetchResponse(b, Init{Header: c.Request.Header})
	}
	n.mswTest("test/protocols/http/request/matching/custom-predicate.node.test.ts > matches requests when the predicate function returns true", func() {
		n.srv.Use(Post(predicate, echo))
		r := n.fetch("POST", "http://localhost/irrelevant", strings.NewReader("hello world"))
		if got := readBody(t, r); r.StatusCode != 200 || got != "hello world" {
			t.Error(r.StatusCode, got)
		}
	}, exchangeOptions{ignoreHeaders: transportHeaders})
	n.mswTest("test/protocols/http/request/matching/custom-predicate.node.test.ts > does not match requests when the predicate function returns false", func() {
		n.srv.Use(Post(predicate, echo))
		n.srv.Fallback = refuse{}
		defer func() { n.srv.Fallback = nil }()
		if err := n.fetchErr("POST", "http://localhost/irrelevant", strings.NewReader("non-matching-request")); err == nil {
			t.Error("expected the request to fail")
		}
	})
	_ = url.Values{}
}

// refuse is a network where every connection is refused, like http://localhost in MSW's
// test environment.
type refuse struct{}

func (refuse) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, &url.Error{Op: "Post", URL: "", Err: io.ErrUnexpectedEOF}
}

func TestMSWHTTPPathParams(t *testing.T) {
	n := defineTestNetwork(t, []Handler{
		Get("https://test.mswjs.io/reflect-url/:url", func(c *Context) *Response {
			return JSON(map[string]string{"url": c.Param("url")})
		}),
	}, ListenOptions{})
	n.mswTest("test/protocols/http/request/matching/path-params-decode.node.test.ts > decodes url componets", func() {
		u := "http://example.com:5001/example"
		r := n.fetch("GET", "https://test.mswjs.io/reflect-url/"+url.QueryEscape(u), nil)
		if got := readBody(t, r); got != `{"url":"http://example.com:5001/example"}` {
			t.Error(got)
		}
	})

	m := defineTestNetwork(t, nil, ListenOptions{})
	optional := func() Handler {
		return Get("http://localhost/user/:id?", func(c *Context) *Response { return JSON(map[string]bool{"mocked": true}) })
	}
	m.mswTest("test/protocols/http/request/matching/path-params-optional.node.test.ts > intercepts a request that fully matches the path", func() {
		m.srv.Use(optional())
		if got := readBody(t, m.fetch("GET", "http://localhost/user/123", nil)); got != `{"mocked":true}` {
			t.Error(got)
		}
	})
	m.mswTest("test/protocols/http/request/matching/path-params-optional.node.test.ts > intercepts a request that partially matches the path", func() {
		m.srv.Use(optional())
		if got := readBody(t, m.fetch("GET", "http://localhost/user", nil)); got != `{"mocked":true}` {
			t.Error(got)
		}
	})
}

func TestMSWHTTPRelativeURL(t *testing.T) {
	// The MSW test runs in jsdom, whose document location is http://localhost/.
	n := defineTestNetwork(t, []Handler{
		Get("/api/movies", func(c *Context) *Response {
			return JSON([]map[string]string{{"title": "The Lord of the Rings"}, {"title": "The Matrix"}})
		}),
	}, ListenOptions{})
	n.srv.BaseURL = "http://localhost/"
	n.mswTest("test/protocols/http/request/matching/relative-url.node.test.ts > responds to a relative URL in jsdom", func() {
		got := readBody(t, n.fetch("GET", "http://localhost/api/movies", nil))
		if got != `[{"title":"The Lord of the Rings"},{"title":"The Matrix"}]` {
			t.Error(got)
		}
	})
}

func TestMSWHTTPRequestCookies(t *testing.T) {
	n := defineTestNetwork(t, []Handler{
		Post("http://localhost/session", func(c *Context) *Response {
			return NewResponse(nil, Init{Header: http.Header{"Set-Cookie": {"sessionId=stored-session"}}})
		}),
		Get("http://localhost/session", func(c *Context) *Response {
			var header *string
			if v := c.Request.Header.Get("Cookie"); v != "" {
				header = &v
			}
			return JSON(struct {
				Cookies      map[string]string `json:"cookies"`
				CookieHeader *string           `json:"cookieHeader"`
			}{c.Cookies, header})
		}),
	})
	n.mswTest("test/protocols/http/request/request-cookies.node.test.ts > does not emulate document cookies when browser globals exist", func() {
		readBody(t, n.fetch("POST", "http://localhost/session", nil))
		if got := readBody(t, n.fetch("GET", "http://localhost/session", nil)); got != `{"cookies":{},"cookieHeader":null}` {
			t.Error(got)
		}
	})
}

func TestMSWResponsePatching(t *testing.T) {
	n := defineTestNetwork(t, nil, ListenOptions{})
	echo := func() string {
		s := routeServer(t, map[string]http.HandlerFunc{"POST /resource": func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			headers := map[string]string{}
			for k, v := range r.Header {
				headers[strings.ToLower(k)] = strings.Join(v, ", ")
			}
			headers["host"] = r.Host
			w.Header().Set("Access-Control-Allow-Headers", "*")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"text": string(b), "requestHeaders": headers})
		}})
		return s.URL + "/resource"
	}
	patch := func(c *Context) *Response {
		resp, err := n.srv.Client().Do(Bypass(c.Request))
		if err != nil {
			panic(err)
		}
		var original struct {
			Text           string            `json:"text"`
			RequestHeaders map[string]string `json:"requestHeaders"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&original)
		resp.Body.Close()
		h := http.Header{}
		for k, v := range original.RequestHeaders {
			h.Set(k, v)
		}
		return FetchResponse(strings.ToUpper(original.Text), Init{Header: h})
	}
	opts := exchangeOptions{ignoreHeaders: append(transportHeaders, "content-type", "transfer-encoding"), ignoreBypassBody: true}
	const file = "test/protocols/http/response-patching.node.test.ts > "
	n.mswTest(file+"supports patching an original HTTP response", func() {
		url := echo()
		n.srv.Use(Post(url, patch))
		r := n.fetch("POST", url, strings.NewReader("world"))
		if got := readBody(t, r); got != "WORLD" || r.Header.Get("Accept") != "*/*" {
			t.Error(got, r.Header)
		}
	}, opts)
	n.mswTest(file+`preserves request "accept" header when patching a response`, func() {
		url := echo()
		n.srv.Use(Post(url, patch))
		r := n.fetch("POST", url, strings.NewReader("world"), "Accept", "application/json")
		if got := readBody(t, r); got != "WORLD" || r.Header.Get("Accept") != "application/json" {
			t.Error(got, r.Header)
		}
	}, opts)
}

func TestMSWURIMatching(t *testing.T) {
	mocked := func(*Context) *Response { return JSON(map[string]bool{"mocked": true}) }
	messageID := func(c *Context) *Response { return JSON(map[string]string{"messageId": c.Param("messageId")}) }
	n := defineTestNetwork(t, []Handler{
		Get("https://api.github.com/made-up", mocked),
		Get("https://test.mswjs.io/messages/:messageId", messageID),
		Get("https://test.mswjs.io/messages/:messageId/items", messageID),
		Get(regexp.MustCompile(`(.+?)\.google\.com/path`), mocked),
		Get(`*/resource\('id'\)`, mocked),
		Get(Predicate(func(r *http.Request, _ map[string]string) (bool, Params) {
			return r.URL.Path == "/" || r.URL.Path == "", nil
		}), func(c *Context) *Response {
			if c.Request.URL.Query().Has("resourceId") {
				return mocked(c)
			}
			return nil
		}),
	})
	const file = "test/protocols/http/request/matching/uri.test.ts > "
	expectBody := func(path, want string) {
		t.Helper()
		if got := readBody(t, n.fetch("GET", path, nil)); got != want {
			t.Errorf("GET %s = %s, want %s", path, got, want)
		}
	}
	for name, c := range map[string][2]string{
		"matches an exact string with the same request URL with a trailing slash":              {"https://api.github.com/made-up/", `{"mocked":true}`},
		"does not match an exact string with a different request URL with a trailing slash":    {"/other/", "original-response"},
		"matches an exact string with the same request URL without a trailing slash":           {"https://api.github.com/made-up", `{"mocked":true}`},
		"does not match an exact string with a different request URL without a trailing slash": {"/other", "original-response"},
		"matches a mask against a matching request URL":                                        {"https://test.mswjs.io/messages/abc-123", `{"messageId":"abc-123"}`},
		"ignores query parameters when matching a mask against a matching request URL":         {"https://test.mswjs.io/messages/abc-123/items?hello=true", `{"messageId":"abc-123"}`},
		"does not match a mask against a non-matching request URL":                             {"/users/def-456", "original-response"},
		"matches a RegExp against a matching request URL":                                      {"https://mswjs.google.com/path", `{"mocked":true}`},
		"does not match a RegExp against a non-matching request URL":                           {"/other", "original-response"},
		"supports escaped parentheses in the request URL":                                      {"/resource('id')", `{"mocked":true}`},
		"matches a relative URL starting with search parameters":                               {"/?resourceId=abc-123", `{"mocked":true}`},
	} {
		n.mswTest(file+name, func() { expectBody(c[0], c[1]) }, exchangeOptions{ignoreBypassBody: true})
	}
}
