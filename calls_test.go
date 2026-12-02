package mock

// Replays the calls of MSW's functions recorded in testdata/msw/calls.jsonl. Each ported
// function has a replayer in callReplayers; fixtures_test.go's checklist marks the rest
// as pending.

import (
	"bytes"
	"fmt"
	"math"
	"net/http"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"mock/internal/fixture"
	"mock/internal/graphql"
	"mock/internal/whatwg"
)

// replayer runs a recorded call and returns an error when the outcome differs.
type replayer func(c fixture.Call) error

var callReplayers = map[string]replayer{
	"utils/get-clean-url-string.getCleanUrlString":                           replayGetCleanUrlString,
	"core/utils/url/is-absolute-url.isAbsoluteUrl":                           replayIsAbsoluteUrl,
	"core/utils/url/get-absolute-url.getAbsoluteUrl":                         replayGetAbsoluteUrl,
	"core/utils/matching/normalize-path.normalizePath":                       replayNormalizePath,
	"core/utils/matching/match-request-url.matchRequestUrl":                  replayMatchRequestUrl,
	"core/utils/request/to-public-url.toPublicUrl":                           replayToPublicUrl,
	"core/utils/internal/is-string-equal.isStringEqual":                      replayIsStringEqual,
	"core/utils/request/get-all-accepted-mime-types.getAllAcceptedMimeTypes": replayAcceptedMimeTypes,
	"core/utils/request/get-request-cookies.getAllRequestCookies":            replayRequestCookies,
	"core/utils/internal/parse-multipart-data.parseMultipartData":            replayMultipart,
	"utils/is-common-asset-request.isCommonAssetRequest":                     replayCommonAsset,
	"core/utils/internal/json-parse.jsonParse":                               replayJSONParse,
	"graphql/parse-graphql-request.parseGraphQLRequest":                      replayParseGraphQLRequest,
	"graphql/parse-graphql-request.parseDocumentNode":                        replayParseDocumentNode,
}

func loadAllCalls(t *testing.T) []fixture.Call {
	t.Helper()
	calls, err := fixture.LoadCalls(filepath.Join("testdata", "msw", "calls.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return calls
}

func TestReplayCalls(t *testing.T) {
	counts := map[string]int{}
	for _, c := range loadAllCalls(t) {
		name := c.Module + "." + c.Fn
		r, ok := callReplayers[name]
		if !ok {
			continue
		}
		counts[name]++
		if err := r(c); err != nil {
			t.Errorf("calls.jsonl:%d %s(%s): %v\n    test: %s", c.Line, c.Fn, argsString(c.Args), err, c.Test)
		}
	}
	for name := range callReplayers {
		if counts[name] == 0 {
			t.Errorf("no recorded calls for %s", name)
		}
	}
	var names []string
	for n, k := range counts {
		names = append(names, fmt.Sprintf("%s=%d", n[strings.LastIndex(n, ".")+1:], k))
	}
	sort.Strings(names)
	t.Logf("replayed: %s", strings.Join(names, " "))
}

func argsString(args []any) string {
	var parts []string
	for _, a := range args {
		parts = append(parts, fmt.Sprintf("%#v", a))
	}
	return strings.Join(parts, ", ")
}

// str returns a recorded string argument; undefined and null are "".
func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case fixture.URL:
		return string(x)
	}
	return ""
}

func want(c fixture.Call, got any, gotErr error) error {
	if c.Throws != nil {
		if gotErr == nil {
			return fmt.Errorf("got %#v, want an exception %v", got, c.Throws)
		}
		return nil
	}
	if gotErr != nil {
		return fmt.Errorf("unexpected error %v, want %#v", gotErr, c.Result)
	}
	if !reflect.DeepEqual(got, c.Result) {
		return fmt.Errorf("got %#v, want %#v", got, c.Result)
	}
	return nil
}

func replayGetCleanUrlString(c fixture.Call) error {
	return want(c, getCleanUrlString(str(c.Args[0])), nil)
}

func replayIsAbsoluteUrl(c fixture.Call) error {
	return want(c, isAbsoluteUrl(str(c.Args[0])), nil)
}

func replayGetAbsoluteUrl(c fixture.Call) error {
	got, err := getAbsoluteUrl(str(c.Args[0]), argAt(c.Args, 1), c.Location)
	return want(c, got, err)
}

func argAt(args []any, i int) string {
	if i < len(args) {
		return str(args[i])
	}
	return ""
}

func replayNormalizePath(c fixture.Call) error {
	if re, ok := c.Args[0].(fixture.RegExp); ok {
		return want(c, re, nil) // RegExp paths are returned as they are
	}
	got, err := normalizePath(str(c.Args[0]), argAt(c.Args, 1), c.Location)
	return want(c, got, err)
}

// jsRegexp compiles a recorded JavaScript regular expression in Go.
func jsRegexp(re fixture.RegExp) (*regexp.Regexp, error) {
	src := re.Source
	if strings.Contains(re.Flags, "i") {
		src = "(?i)" + src
	}
	return regexp.Compile(src)
}

func replayMatchRequestUrl(c fixture.Call) error {
	u, err := whatwg.Parse(str(c.Args[0]), nil)
	if err != nil {
		return err
	}
	var m match
	switch p := c.Args[1].(type) {
	case fixture.RegExp:
		if strings.Contains(p.Flags, "g") {
			return nil // Go has no global RegExp; mock does not support it
		}
		re, err := jsRegexp(p)
		if err != nil {
			return err
		}
		m = matchRequestUrlRegexp(u, re)
	default:
		m, err = matchRequestUrl(u, str(p), argAt(c.Args, 2), c.Location)
		if c.Throws != nil || err != nil {
			return want(c, nil, err)
		}
	}
	return compareMatch(m, c.Result)
}

func compareMatch(m match, result any) error {
	o := result.(*fixture.Object)
	wantMatches := o.Values["matches"].(bool)
	wantParams := Params{}
	for k, v := range o.Values["params"].(*fixture.Object).Values {
		switch x := v.(type) {
		case string:
			wantParams[k] = []string{x}
		case []any:
			for _, s := range x {
				wantParams[k] = append(wantParams[k], s.(string))
			}
		case fixture.Undefined:
		default:
			return fmt.Errorf("unexpected param %s=%#v", k, v)
		}
	}
	if m.Matches != wantMatches || !reflect.DeepEqual(m.Params, wantParams) {
		return fmt.Errorf("got %v %v, want %v %v", m.Matches, m.Params, wantMatches, wantParams)
	}
	return nil
}

func replayToPublicUrl(c fixture.Call) error {
	u, err := whatwg.Parse(str(c.Args[0]), nil)
	if err != nil {
		return want(c, nil, err)
	}
	return want(c, toPublicUrl(u, c.Location), nil)
}

func replayIsStringEqual(c fixture.Call) error {
	return want(c, isStringEqual(str(c.Args[0]), str(c.Args[1])), nil)
}

func replayAcceptedMimeTypes(c fixture.Call) error {
	var accept *string
	if s, ok := c.Args[0].(string); ok {
		accept = &s
	}
	got := getAllAcceptedMimeTypes(accept)
	wantList := []string{}
	for _, v := range c.Result.([]any) {
		wantList = append(wantList, v.(string))
	}
	if !reflect.DeepEqual(got, wantList) {
		return fmt.Errorf("got %q, want %q", got, wantList)
	}
	return nil
}

func replayRequestCookies(c fixture.Call) error {
	req := c.Args[0].(*fixture.Request)
	got := map[string]string{}
	if v := req.Headers.Get("cookie"); len(v) > 0 {
		got = parseCookies(v[0])
	}
	wantMap := map[string]string{}
	for k, v := range c.Result.(*fixture.Object).Values {
		wantMap[k] = v.(string)
	}
	if !reflect.DeepEqual(got, wantMap) {
		return fmt.Errorf("got %q, want %q", got, wantMap)
	}
	return nil
}

func replayMultipart(c fixture.Call) error {
	contentType := ""
	if len(c.Args) > 1 {
		if h, ok := c.Args[1].(fixture.Headers); ok {
			if v := h.Get("content-type"); len(v) > 0 {
				contentType = strings.Join(v, ", ")
			}
		}
	}
	got := parseMultipartData(str(c.Args[0]), contentType)
	if _, undefined := c.Result.(fixture.Undefined); undefined {
		if got != nil {
			return fmt.Errorf("got %#v, want undefined", got)
		}
		return nil
	}
	if got == nil {
		return fmt.Errorf("got undefined, want %#v", c.Result)
	}
	wantBody := map[string][]any{}
	for k, v := range c.Result.(*fixture.Object).Values {
		list, isList := v.([]any)
		if !isList {
			list = []any{v}
		}
		for _, x := range list {
			switch f := x.(type) {
			case string:
				wantBody[k] = append(wantBody[k], f)
			case fixture.File:
				wantBody[k] = append(wantBody[k], &MultipartFile{Name: f.Name, ContentType: f.Type, Body: str(f.Body)})
			}
		}
	}
	if !reflect.DeepEqual(multipartString(got), multipartString(wantBody)) {
		return fmt.Errorf("got %s, want %s", multipartString(got), multipartString(wantBody))
	}
	return nil
}

func multipartString(body map[string][]any) string {
	var keys []string
	for k := range body {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		for _, v := range body[k] {
			if f, ok := v.(*MultipartFile); ok {
				fmt.Fprintf(&b, "%s=file(%q %q %q) ", k, f.Name, f.ContentType, f.Body)
			} else {
				fmt.Fprintf(&b, "%s=%q ", k, v)
			}
		}
	}
	return b.String()
}

func replayCommonAsset(c fixture.Call) error {
	req := c.Args[0].(*fixture.Request)
	u, err := whatwg.Parse(req.URL, nil)
	if err != nil {
		return err
	}
	return want(c, isCommonAssetRequest(u), nil)
}

func replayJSONParse(c fixture.Call) error {
	got, ok := jsonParse(str(c.Args[0]))
	if _, undefined := c.Result.(fixture.Undefined); undefined {
		if ok {
			return fmt.Errorf("got %#v, want undefined", got)
		}
		return nil
	}
	if !ok {
		return fmt.Errorf("parse failed, want %#v", c.Result)
	}
	if !jsonEqual(got, c.Result) {
		return fmt.Errorf("got %#v, want %#v", got, c.Result)
	}
	return nil
}

// jsonEqual compares a Go JSON value with a recorded JavaScript value.
func jsonEqual(got, wantV any) bool {
	switch w := wantV.(type) {
	case *fixture.Object:
		g, ok := got.(map[string]any)
		if !ok || len(g) != len(w.Keys) {
			return false
		}
		for _, k := range w.Keys {
			if !jsonEqual(g[k], w.Values[k]) {
				return false
			}
		}
		return true
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(w) {
			return false
		}
		for i := range w {
			if !jsonEqual(g[i], w[i]) {
				return false
			}
		}
		return true
	case float64:
		g, ok := got.(float64)
		return ok && (g == w || (math.IsNaN(g) && math.IsNaN(w)))
	}
	return reflect.DeepEqual(got, wantV)
}

// fixtureDocument converts a recorded graphql-js DocumentNode.
func fixtureDocument(v any) *graphql.Document {
	doc := &graphql.Document{}
	defs, _ := v.(*fixture.Object).Get("definitions")
	for _, d := range defs.([]any) {
		obj := d.(*fixture.Object)
		def := graphql.Definition{}
		def.Kind, _ = obj.Values["kind"].(string)
		def.Operation, _ = obj.Values["operation"].(string)
		if name, ok := obj.Values["name"].(*fixture.Object); ok {
			def.Name, _ = name.Values["value"].(string)
		}
		doc.Definitions = append(doc.Definitions, def)
	}
	return doc
}

// undefinedIfEmpty spells "" as a recorded undefined.
func undefinedIfEmpty(s string) any {
	if s == "" {
		return fixture.Undefined{}
	}
	return s
}

func replayParseDocumentNode(c fixture.Call) error {
	name := ""
	if len(c.Args) > 1 {
		name = str(c.Args[1])
	}
	opType, opName := parseDocumentNode(fixtureDocument(c.Args[0]), name)
	got := map[string]any{"operationType": undefinedIfEmpty(opType), "operationName": undefinedIfEmpty(opName)}
	w := c.Result.(*fixture.Object)
	wantMap := map[string]any{"operationType": fixture.Undefined{}, "operationName": fixture.Undefined{}}
	for k, v := range w.Values {
		wantMap[k] = v
	}
	if !reflect.DeepEqual(got, wantMap) {
		return fmt.Errorf("got %#v, want %#v", got, wantMap)
	}
	return nil
}

func replayParseGraphQLRequest(c fixture.Call) error {
	fr := c.Args[0].(*fixture.Request)
	var body []byte
	if s, ok := fr.Body.(string); ok {
		body = []byte(s)
	}
	r, err := http.NewRequest(fr.Method, fr.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	for _, h := range fr.Headers {
		r.Header.Add(h[0], h[1])
	}
	u, err := whatwg.Parse(fr.URL, nil)
	if err != nil {
		return err
	}
	parsed, err := parseGraphQLRequest(r, u, body)
	if c.Throws != nil {
		e := c.Throws.(fixture.Error)
		if err == nil || "[MSW] "+err.Error() != e.Message {
			return fmt.Errorf("got error %v, want %q", err, e.Message)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("unexpected error %v", err)
	}
	if _, undefined := c.Result.(fixture.Undefined); undefined {
		if parsed != nil {
			return fmt.Errorf("got %#v, want undefined", parsed)
		}
		return nil
	}
	if parsed == nil {
		return fmt.Errorf("got undefined, want %#v", c.Result)
	}
	w := c.Result.(*fixture.Object)
	var variables any = fixture.Undefined{}
	if parsed.Variables != nil {
		variables = parsed.Variables
	}
	checks := []struct {
		key string
		got any
	}{
		{"query", parsed.Query}, {"operationType", undefinedIfEmpty(parsed.OperationType)},
		{"operationName", undefinedIfEmpty(parsed.OperationName)}, {"variables", variables},
	}
	for _, ch := range checks {
		wv := w.Values[ch.key]
		if _, ok := wv.(fixture.Undefined); ok {
			if _, ok := ch.got.(fixture.Undefined); !ok {
				return fmt.Errorf("%s: got %#v, want undefined", ch.key, ch.got)
			}
			continue
		}
		if !jsonEqual(ch.got, wv) {
			return fmt.Errorf("%s: got %#v, want %#v", ch.key, ch.got, wv)
		}
	}
	return nil
}
