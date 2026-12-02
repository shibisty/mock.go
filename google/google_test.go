package google

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mock"
	"mock/internal/jsonv"
)

// Ports of gapic-showcase's TestGRPCToHTTP, TestHTTPToGRPC and TestErrorResponse
// (util/genrest/resttools/error_response_test.go).
func TestCanonicalMapping(t *testing.T) {
	for _, c := range []struct {
		code Code
		want int
	}{{Aborted, 409}, {100, 500}, {-1, 500}} {
		if got := c.code.HTTPStatus(); got != c.want {
			t.Errorf("%v: %d", c.code, got)
		}
	}
	for _, c := range []struct {
		status int
		want   Code
	}{{200, OK}, {299, OK}, {350, Unknown}, {403, PermissionDenied}, {499, Canceled}, {498, FailedPrecondition},
		{503, Unavailable}, {599, Internal}, {149, Unknown}, {416, OutOfRange}, {700, Unknown}} {
		if got := CodeFromHTTP(c.status); got != c.want {
			t.Errorf("%d: %v", c.status, got)
		}
	}
	for c := OK; c <= Unauthenticated; c++ {
		if p, ok := ParseCode(c.String()); !ok || p != c {
			t.Error(c)
		}
	}
	if Code(99).String() != "UNKNOWN" || Canceled.String() != "CANCELLED" {
		t.Error("names")
	}
	if _, ok := ParseCode("CANCELED"); ok {
		t.Error("CANCELED")
	}
}

func compact(r *mock.Response) string { return strings.TrimSpace(string(r.Body)) }

func TestErrorResponse(t *testing.T) {
	compactReq := httptest.NewRequest("GET", "/?prettyPrint=false", nil)
	for _, c := range []struct {
		status     *Status
		wantStatus int
		want       string
	}{
		{FromHTTP(500, "Had an issue").With(ErrorInfo{Reason: "foo"}), 500,
			`{"error":{"code":500,"message":"Had an issue","status":"INTERNAL","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"foo"}]}}`},
		{FromHTTP(400, "The request was bad"), 400, `{"error":{"code":400,"message":"The request was bad","status":"INVALID_ARGUMENT"}}`},
		{FromHTTP(500, "Had multiple issues").With(ErrorInfo{Reason: "foo"}, BadRequest{FieldViolations: []FieldViolation{{Field: "an offending field", Description: "a description", Reason: "a reason"}}}), 500,
			`{"error":{"code":500,"message":"Had multiple issues","status":"INTERNAL","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"foo"},{"@type":"type.googleapis.com/google.rpc.BadRequest","fieldViolations":[{"field":"an offending field","description":"a description","reason":"a reason"}]}]}}`},
		{Errorf(Internal, "Had an issue").With(ErrorInfo{Reason: "foo"}), 500,
			`{"error":{"code":500,"message":"Had an issue","status":"INTERNAL","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"foo"}]}}`},
		{Errorf(InvalidArgument, "The request was bad"), 400, `{"error":{"code":400,"message":"The request was bad","status":"INVALID_ARGUMENT"}}`},
	} {
		r := c.status.Response(compactReq)
		if r.Status != c.wantStatus || compact(r) != c.want {
			t.Errorf("%d %s\nwant %s", r.Status, r.Body, c.want)
		}
	}
}

func TestJSON(t *testing.T) {
	body := jsonv.FromPairs(jsonv.Pair{Key: "files", Value: []any{}}, jsonv.Pair{Key: "kind", Value: "drive#fileList"},
		jsonv.Pair{Key: "nested", Value: jsonv.FromPairs(jsonv.Pair{Key: "a<b", Value: 1.0})})
	r := JSON(httptest.NewRequest("GET", "/", nil), body)
	want := "{\n  \"files\": [],\n  \"kind\": \"drive#fileList\",\n  \"nested\": {\n    \"a<b\": 1\n  }\n}\n"
	if string(r.Body) != want || r.Status != 200 || r.Header.Get("Content-Type") != "application/json; charset=UTF-8" ||
		strings.Join(r.Header.Values("Vary"), ",") != "Origin,X-Origin,Referer" {
		t.Errorf("%q %v", r.Body, r.Header)
	}
	for q, pretty := range map[string]bool{"": true, "?prettyPrint=false": false, "?$prettyPrint=false": false, "?prettyPrint=true": true, "?prettyPrint=": true} {
		if PrettyPrint(httptest.NewRequest("GET", "/"+q, nil)) != pretty {
			t.Error(q)
		}
	}
	if !PrettyPrint(nil) {
		t.Error("nil")
	}
	r = JSON(httptest.NewRequest("GET", "/?prettyPrint=false", nil), map[string]any{"b": 1, "a": "<"}, mock.Init{Status: 201, Header: http.Header{"content-type": {"application/x"}, "Vary": {"X"}}})
	if string(r.Body) != `{"a":"<","b":1}` || r.Status != 201 || r.Header.Get("Content-Type") != "application/x" || r.Header.Get("Vary") != "X" {
		t.Errorf("%s %v", r.Body, r.Header)
	}
	if r := JSON(nil, []byte(nil)); string(r.Body) != "null\n" {
		t.Errorf("%q", r.Body)
	}
	defer func() {
		if recover() == nil {
			t.Error("no panic")
		}
	}()
	JSON(nil, func() {})
}

// FormatDuration follows protobuf-go's protojson (google.protobuf.Duration).
func TestFormatDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0: "0s", time.Nanosecond: "0.000000001s", -time.Nanosecond: "-0.000000001s", time.Microsecond: "0.000001s",
		10 * time.Millisecond: "0.010s", 1500 * time.Millisecond: "1.500s", -1500 * time.Millisecond: "-1.500s",
		time.Hour: "3600s", time.Second + time.Nanosecond: "1.000000001s", 1234567 * time.Microsecond: "1.234567s",
	} {
		if got := FormatDuration(d); got != want {
			t.Errorf("%v: %s, want %s", d, got, want)
		}
	}
}

func TestStatus(t *testing.T) {
	s := Errorf(NotFound, "Book %q not found.", "x")
	if s.Error() != `NOT_FOUND: Book "x" not found.` || s.Status() != 404 {
		t.Error(s.Error())
	}
	var err error = fmt.Errorf("wrapped: %w", s)
	if FromError(err) != s {
		t.Error("FromError")
	}
	if f := FromError(errors.New("boom")); f.Code != Internal || f.Message != "boom" {
		t.Error(f)
	}
	r := Error(httptest.NewRequest("GET", "/?prettyPrint=false", nil), Unauthenticated, "no", ErrorInfo{Reason: "X", Domain: "d", Metadata: map[string]string{"b": "2", "a": "1"}})
	if compact(r) != `{"error":{"code":401,"message":"no","status":"UNAUTHENTICATED","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"X","domain":"d","metadata":{"a":"1","b":"2"}}]}}` {
		t.Error(compact(r))
	}
	if (Any{Type: "https://x.example/T"}).TypeURL() != "https://x.example/T" || (Any{Type: "a.B"}).TypeURL() != "type.googleapis.com/a.B" {
		t.Error("Any")
	}
	empty := &Status{Code: OK}
	empty.With(RetryInfo{}, DebugInfo{}, QuotaFailure{}, Any{Type: "x.Y"}).WithErrors(ErrorItem{ExtendedHelp: "h", SendReport: "s"})
	if b, _ := jsonv.Stringify(empty.Body()); b != `{"error":{"code":200,"errors":[{"extendedHelp":"h","sendReport":"s"}],"status":"OK","details":[{"@type":"type.googleapis.com/google.rpc.RetryInfo"},{"@type":"type.googleapis.com/google.rpc.DebugInfo"},{"@type":"type.googleapis.com/google.rpc.QuotaFailure"},{"@type":"type.googleapis.com/x.Y"}]}}` {
		t.Error(b)
	}
}

func TestParsePageRequest(t *testing.T) {
	for q, want := range map[string]PageRequest{
		"":                                 {},
		"?pageSize=10&pageToken=abc":       {PageSize: 10, PageToken: "abc"},
		"?page_size=5&page_token=t&skip=3": {PageSize: 5, PageToken: "t", Skip: 3},
		"?pageSize=-1":                     {PageSize: -1},
	} {
		got, err := ParsePageRequest(httptest.NewRequest("GET", "/"+q, nil))
		if err != nil || got != want {
			t.Errorf("%s: %+v %v", q, got, err)
		}
	}
	for q, msg := range map[string]string{
		"?pageSize=ten":        `Invalid value at 'page_size' (TYPE_INT32), "ten"`,
		"?pageSize=3000000000": `Invalid value at 'page_size' (TYPE_INT32), "3000000000"`,
		"?pageSize=%201":       `Invalid value at 'page_size' (TYPE_INT32), " 1"`,
		"?skip=1.5":            `Invalid value at 'skip' (TYPE_INT32), "1.5"`,
	} {
		_, err := ParsePageRequest(httptest.NewRequest("GET", "/"+q, nil))
		if err == nil || err.Code != InvalidArgument || err.Message != msg {
			t.Errorf("%s: %v", q, err)
		}
	}
}

// AIP-158 rules.
func TestPager(t *testing.T) {
	items := make([]int, 25)
	for i := range items {
		items[i] = i
	}
	p := Pager{DefaultPageSize: 10, MaxPageSize: 20}
	collect := func(size int, args ...string) ([]int, int) {
		var all []int
		pages := 0
		req := PageRequest{PageSize: size}
		for {
			page, next, err := Paginate(p, items, req, args...)
			if err != nil {
				t.Fatal(err)
			}
			pages++
			all = append(all, page...)
			if next == "" {
				return all, pages
			}
			if strings.ContainsAny(next, "+/=") {
				t.Errorf("token %q is not URL-safe", next)
			}
			req.PageToken = next
		}
	}
	for size, wantPages := range map[int]int{0: 3, 7: 4, 20: 2, 25: 2, 100: 2, 1: 25} {
		all, pages := collect(size, "parent", "filter")
		if len(all) != 25 || pages != wantPages || all[24] != 24 {
			t.Errorf("size %d: %d items in %d pages", size, len(all), pages)
		}
	}
	// The page size can change between pages.
	page, next, _ := Paginate(p, items, PageRequest{PageSize: 3})
	page2, _, _ := Paginate(p, items, PageRequest{PageSize: 5, PageToken: next})
	if fmt.Sprint(page, page2) != "[0 1 2] [3 4 5 6 7]" {
		t.Error(page, page2)
	}
	// Other arguments must not change.
	_, next, _ = Paginate(p, items, PageRequest{PageSize: 3}, "filter=a")
	if _, _, err := Paginate(p, items, PageRequest{PageToken: next}, "filter=b"); err == nil || err.Code != InvalidArgument || err.Message != "The field `page_token` is invalid." {
		t.Error(err)
	}
	// Tokens of another pager are invalid; so is garbage.
	if _, _, err := Paginate(Pager{Key: "other"}, items, PageRequest{PageToken: next}, "filter=a"); err == nil {
		t.Error("other pager")
	}
	for _, tok := range []string{"x", "AAAA", "AAAAAAAAAAAAAAAAAAAAAA", strings.Repeat("_", 22)} {
		if _, _, err := Paginate(p, items, PageRequest{PageToken: tok}); err == nil {
			t.Error(tok)
		}
	}
	if _, _, err := Paginate(p, items, PageRequest{PageSize: -1}); err == nil || err.Message != "the page size provided must not be negative." {
		t.Error(err)
	}
	if _, _, err := Paginate(p, items, PageRequest{Skip: -1}); err == nil || err.Code != InvalidArgument {
		t.Error(err)
	}
	// skip counts resources; past the end it is an empty page without a token.
	page, next, _ = Paginate(p, items, PageRequest{PageSize: 2, Skip: 5})
	if fmt.Sprint(page) != "[5 6]" || next == "" {
		t.Error(page)
	}
	page, _, _ = Paginate(p, items, PageRequest{PageSize: 2, Skip: 1, PageToken: next})
	if fmt.Sprint(page) != "[8 9]" {
		t.Error(page)
	}
	page, next, err := Paginate(p, items, PageRequest{Skip: 100})
	if len(page) != 0 || next != "" || err != nil {
		t.Error(page, next)
	}
	// Defaults: 50 and 1000.
	big := make([]int, 2000)
	if page, _, _ := Paginate(Pager{}, big, PageRequest{}); len(page) != 50 {
		t.Error(len(page))
	}
	if page, _, _ := Paginate(Pager{}, big, PageRequest{PageSize: 5000}); len(page) != 1000 {
		t.Error(len(page))
	}
	if page, next, _ := Paginate(p, []int{}, PageRequest{}); len(page) != 0 || next != "" {
		t.Error("empty")
	}
}

func TestListHandler(t *testing.T) {
	books := []string{"a", "b", "c", "d", "e"}
	srv := mock.NewHTTPServer(mock.Get("/v1/books", func(c *mock.Context) *mock.Response {
		req, err := ParsePageRequest(c.Request)
		if err != nil {
			return err.Response(c.Request)
		}
		page, next, err := Paginate(Pager{DefaultPageSize: 2}, books, req)
		if err != nil {
			return err.Response(c.Request)
		}
		body := jsonv.FromPairs(jsonv.Pair{Key: "books", Value: toAny(page)})
		if next != "" {
			body.Set("nextPageToken", next)
		}
		return JSON(c.Request, body)
	}))
	ts := httptest.NewServer(srv)
	defer ts.Close()
	var got []string
	token := ""
	for {
		resp, err := http.Get(ts.URL + "/v1/books?prettyPrint=false&pageToken=" + token)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		v, _ := jsonv.Parse(string(b))
		o := v.(*jsonv.Object)
		for _, x := range o.Value("books").([]any) {
			got = append(got, x.(string))
		}
		next, _ := o.Value("nextPageToken").(string)
		if next == "" {
			break
		}
		token = next
	}
	if strings.Join(got, "") != "abcde" {
		t.Error(got)
	}
	resp, _ := http.Get(ts.URL + "/v1/books?pageSize=-2")
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 400 || !strings.Contains(string(b), "\"status\": \"INVALID_ARGUMENT\"") {
		t.Errorf("%d %s", resp.StatusCode, b)
	}
	resp, _ = http.Get(ts.URL + "/v1/books?pageSize=x")
	if resp.StatusCode != 400 {
		t.Error(resp.StatusCode)
	}
}

func toAny(s []string) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}
