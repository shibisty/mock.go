package mock

// Comparison of the Go server's request life cycle with the one recorded from MSW's own
// tests (testdata/msw/exchanges.jsonl). The Go tests in msw_*_test.go port MSW's tests one
// by one; each calls checkExchanges with the name of the MSW test it ports.

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"

	"mock/internal/fixture"
)

var (
	exchangesOnce   sync.Once
	exchangesByTest map[string][]fixture.Exchange
	exchangesErr    error
	portedTests     = map[string]bool{}
	portedMu        sync.Mutex
)

func recordedExchanges(t *testing.T, test string) []fixture.Exchange {
	t.Helper()
	exchangesOnce.Do(func() {
		all, err := fixture.LoadExchanges(filepath.Join("testdata", "msw", "exchanges.jsonl"))
		exchangesErr = err
		exchangesByTest = map[string][]fixture.Exchange{}
		for _, e := range all {
			exchangesByTest[e.Test] = append(exchangesByTest[e.Test], e)
		}
	})
	if exchangesErr != nil {
		t.Fatal(exchangesErr)
	}
	ex, ok := exchangesByTest[test]
	if !ok {
		t.Fatalf("no recorded exchanges for %q", test)
	}
	portedMu.Lock()
	portedTests[test] = true
	portedMu.Unlock()
	return ex
}

// recorder collects the Go server's events.
type recorder struct {
	mu     sync.Mutex
	events []recordedEvent
	remove func()
}

type recordedEvent struct {
	kind      string
	requestID string
	method    string
	url       string
	reqBody   string
	status    int
	statusTxt string
	headers   [][2]string
	resBody   *string
}

func record(srv *Server) *recorder {
	rec := &recorder{}
	rec.remove = srv.On("*", func(e Event) {
		if e.Type == "request:end" {
			return
		}
		re := recordedEvent{kind: e.Type, requestID: e.RequestID}
		if e.Request != nil {
			re.method = e.Request.Method
			if u, err := whatwgURL(e.Request); err == nil {
				re.url = u.Href()
			}
			if e.Request.GetBody != nil {
				if b, err := e.Request.GetBody(); err == nil {
					data, _ := io.ReadAll(b)
					re.reqBody = string(data)
				}
			}
		}
		if e.Response != nil {
			re.status = e.Response.StatusCode
			re.statusTxt = strings.TrimSpace(strings.TrimPrefix(e.Response.Status, fmt.Sprint(e.Response.StatusCode)))
			re.headers = fetchHeaderEntries(e.Response.Header)
			if e.Response.Body != nil && e.Response.Body != http.NoBody {
				data, _ := io.ReadAll(e.Response.Body)
				e.Response.Body = io.NopCloser(bytes.NewReader(data))
				s := string(data)
				re.resBody = &s
			}
		}
		rec.mu.Lock()
		rec.events = append(rec.events, re)
		rec.mu.Unlock()
	})
	return rec
}

// exchangeOptions relax the comparison where Go and Node.js differ for reasons outside
// MSW: the client (Go's http.Client sends other request headers than undici) or the real
// servers a passthrough reaches.
type exchangeOptions struct {
	// bypassHeaders compares the headers of passed-through responses (off by default:
	// Go's and Node.js's test servers add different ones).
	bypassHeaders bool
	// ignoreHeaders are response headers left out of the comparison.
	ignoreHeaders []string
	// ignoreBypassBody leaves out the bodies of passed-through responses (the test
	// server's own output, which differs between Node.js and Go).
	ignoreBypassBody bool
}

var stackRe = regexp.MustCompile(`"stack":"(?:[^"\\]|\\.)*"`)

var ephemeralPort = regexp.MustCompile(`(127\.0\.0\.1|localhost|\[::1\]):(\d{5})\b`)

// normalizePorts maps the ports of local test servers to 40001, 40002, ... in order of
// appearance, as scripts/fixtures/msw/finalize.mjs does.
func normalizePorts(s string, ports map[string]string) string {
	return ephemeralPort.ReplaceAllStringFunc(s, func(m string) string {
		sub := ephemeralPort.FindStringSubmatch(m)
		if sub[2] < "30000" {
			return m
		}
		p, ok := ports[sub[2]]
		if !ok {
			p = fmt.Sprint(40001 + len(ports))
			ports[sub[2]] = p
		}
		return sub[1] + ":" + p
	})
}

// describe renders one request's events for comparison.
func (e recordedEvent) describe(opts exchangeOptions) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s %s", e.kind, e.method, e.url)
	if e.reqBody != "" {
		fmt.Fprintf(&b, " body=%q", e.reqBody)
	}
	if e.kind == "response:mocked" || e.kind == "response:bypass" {
		fmt.Fprintf(&b, " -> %d %q", e.status, e.statusTxt)
		if e.kind == "response:mocked" || opts.bypassHeaders {
			for _, h := range e.headers {
				if contains2(opts.ignoreHeaders, h[0]) {
					continue
				}
				fmt.Fprintf(&b, " [%s: %s]", h[0], h[1])
			}
		}
		// A null body and an empty one are the same thing to a Go client (Response.Body is
		// never nil), so they compare equal.
		body := ""
		if e.resBody != nil && !(e.kind == "response:bypass" && opts.ignoreBypassBody) {
			body = *e.resBody
		}
		// Stack traces of unhandled exceptions are JavaScript's in MSW and Go's here.
		body = stackRe.ReplaceAllString(body, `"stack":"<stack>"`)
		fmt.Fprintf(&b, " body=%q", body)
	}
	return b.String()
}

func contains2(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

func fromFixture(e fixture.Exchange) recordedEvent {
	re := recordedEvent{kind: e.Kind, requestID: fmt.Sprint(e.RequestID)}
	if e.Request != nil {
		re.method = e.Request.Method
		re.url = e.Request.URL
		if s, ok := e.Request.Body.(string); ok {
			re.reqBody = s
		}
	}
	if e.Response != nil {
		re.status = e.Response.Status
		re.statusTxt = e.Response.StatusText
		for _, h := range e.Response.Headers {
			re.headers = append(re.headers, [2]string{h[0], h[1]})
		}
		switch b := e.Response.Body.(type) {
		case string:
			re.resBody = &b
		case []byte:
			s := string(b)
			re.resBody = &s
		}
	}
	return re
}

// groups renders each request's events as one line and sorts the lines, so that
// concurrent requests compare independently of their order.
func groups(events []recordedEvent, opts exchangeOptions, ports map[string]string) []string {
	byID := map[string][]string{}
	var order []string
	bodies := map[string]string{}
	for _, e := range events {
		if _, ok := byID[e.requestID]; !ok {
			order = append(order, e.requestID)
		}
		if e.reqBody != "" {
			bodies[e.requestID] = e.reqBody
		}
		// Bodies read by a handler are recorded only at request:start in MSW; use that one.
		if e.reqBody == "" && bodies[e.requestID] != "" {
			e.reqBody = bodies[e.requestID]
		}
		byID[e.requestID] = append(byID[e.requestID], normalizePorts(e.describe(opts), ports))
	}
	var out []string
	for _, id := range order {
		out = append(out, strings.Join(byID[id], "\n    "))
	}
	sort.Strings(out)
	return out
}

// checkExchanges compares the Go events with the ones recorded for an MSW test.
func (rec *recorder) check(t *testing.T, test string, opts ...exchangeOptions) {
	t.Helper()
	var o exchangeOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	want := recordedExchanges(t, test)
	var wantEvents []recordedEvent
	for _, e := range want {
		wantEvents = append(wantEvents, fromFixture(e))
	}
	rec.mu.Lock()
	got := append([]recordedEvent{}, rec.events...)
	rec.events = nil
	rec.mu.Unlock()
	g := groups(got, o, map[string]string{})
	w := groups(wantEvents, o, map[string]string{})
	if strings.Join(g, "\n") != strings.Join(w, "\n") {
		t.Errorf("exchanges differ from MSW test %q\n--- got\n  %s\n--- want\n  %s", test,
			strings.Join(g, "\n  "), strings.Join(w, "\n  "))
	}
}
