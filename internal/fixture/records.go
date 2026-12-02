package fixture

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Call is one recorded call of a reference function.
type Call struct {
	Module string // module path inside the reference package, e.g. "core/utils/matching/normalize-path"
	Fn     string // exported name; static methods as "Class.method"
	Test   string // "<test file> > <test name>" of the reference test that made the call
	// Location is the document location of the test's environment (jsdom), "" in Node.js.
	Location string
	Args     []any
	// Result is set when the call returned; Throws when it threw. Async calls report the
	// settled value of the returned promise.
	Result any
	Throws any
	Async  bool
	Line   int // line in the recording, for error messages
}

// Exchange is one life-cycle event of a request that a reference setupServer() saw.
type Exchange struct {
	Kind      string // request:start, request:match, request:unhandled, response:mocked, response:bypass, unhandledException
	Test      string
	Location  string
	RequestID int // per test, in order of first appearance
	Request   *Request
	Response  *Response
	Error     *Error
	Line      int
}

// PrismCase is one spec file of Prism's test harness with Prism's recorded answer.
type PrismCase struct {
	File   string   // path below testdata/prism/harness
	Test   string   // the case's description
	Server []string // Prism CLI arguments; "${document}" stands for the spec file
	// Dynamic marks cases whose answer Prism generates at random (-d, Prefer: dynamic=true,
	// ?__dynamic=true): their bodies differ on every run and are checked against the schema.
	Dynamic   bool
	Exchanges []PrismExchange
	Line      int
}

// PrismExchange is one HTTP request the harness's curl command sent and Prism's answer.
type PrismExchange struct {
	Request  PrismRequest
	Response PrismResponse
}

// PrismRequest is a request as it arrived on the wire.
type PrismRequest struct {
	Method  string
	Target  string // request-target: path and query
	Headers Headers
	Body    any // string, []byte or nil
}

// PrismResponse is Prism's answer, without transport headers (Date, Connection, ...).
type PrismResponse struct {
	Status     int
	StatusText string
	Headers    Headers
	Body       any // string or []byte
}

// readLines calls fn for every non-empty line of a JSON Lines file.
func readLines(path string, fn func(line int, obj *Object) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	n := 0
	for sc.Scan() {
		n++
		if len(bytes.TrimSpace(sc.Bytes())) == 0 {
			continue
		}
		v, err := Decode(sc.Bytes())
		if err != nil {
			return fmt.Errorf("%s:%d: %w", path, n, err)
		}
		obj, ok := v.(*Object)
		if !ok {
			return fmt.Errorf("%s:%d: not an object", path, n)
		}
		if err := fn(n, obj); err != nil {
			return fmt.Errorf("%s:%d: %w", path, n, err)
		}
	}
	return sc.Err()
}

// LoadCalls reads a calls recording (calls.jsonl, url-calls.jsonl).
func LoadCalls(path string) ([]Call, error) {
	var calls []Call
	err := readLines(path, func(line int, o *Object) error {
		args, ok := o.Values["args"].([]any)
		if !ok {
			return fmt.Errorf("call without args")
		}
		c := Call{
			Module:   str(o, "module"),
			Fn:       str(o, "fn"),
			Test:     str(o, "test"),
			Location: str(o, "location"),
			Args:     args,
			Line:     line,
		}
		c.Async, _ = o.Values["async"].(bool)
		if v, ok := o.Get("throws"); ok {
			c.Throws = v
		} else if v, ok := o.Get("result"); ok {
			c.Result = v
		} else {
			return fmt.Errorf("call without result or throws")
		}
		calls = append(calls, c)
		return nil
	})
	return calls, err
}

// LoadExchanges reads an exchanges recording (exchanges.jsonl).
func LoadExchanges(path string) ([]Exchange, error) {
	var out []Exchange
	err := readLines(path, func(line int, o *Object) error {
		e := Exchange{Kind: str(o, "kind"), Test: str(o, "test"), Location: str(o, "location"), Line: line}
		if id, ok := o.Values["requestId"].(float64); ok {
			e.RequestID = int(id)
		}
		if r, ok := o.Values["request"].(*Request); ok {
			e.Request = r
		}
		if r, ok := o.Values["response"].(*Response); ok {
			e.Response = r
		}
		if eo, ok := o.Values["error"].(*Object); ok {
			e.Error = &Error{Name: str(eo, "name"), Message: str(eo, "message")}
		}
		if e.Kind == "" {
			return fmt.Errorf("exchange without kind")
		}
		out = append(out, e)
		return nil
	})
	return out, err
}

// LoadPrism reads Prism's recorded harness (recorded.jsonl).
func LoadPrism(path string) ([]PrismCase, error) {
	var out []PrismCase
	err := readLines(path, func(line int, o *Object) error {
		c := PrismCase{File: str(o, "file"), Test: str(o, "test"), Line: line}
		c.Dynamic, _ = o.Values["dynamic"].(bool)
		for _, a := range list(o.Values["server"]) {
			s, _ := a.(string)
			c.Server = append(c.Server, s)
		}
		for _, ev := range list(o.Values["exchanges"]) {
			eo, ok := ev.(*Object)
			if !ok {
				return fmt.Errorf("bad exchange")
			}
			req, ok1 := eo.Values["request"].(*Object)
			res, ok2 := eo.Values["response"].(*Object)
			if !ok1 || !ok2 {
				return fmt.Errorf("exchange without request or response")
			}
			reqH, err := headers(req.Values["headers"])
			if err != nil {
				return err
			}
			resH, err := headers(res.Values["headers"])
			if err != nil {
				return err
			}
			status, _ := res.Values["status"].(float64)
			c.Exchanges = append(c.Exchanges, PrismExchange{
				Request: PrismRequest{
					Method:  str(req, "method"),
					Target:  str(req, "target"),
					Headers: reqH,
					Body:    emptyToNil(req.Values["body"]),
				},
				Response: PrismResponse{
					Status:     int(status),
					StatusText: str(res, "statusText"),
					Headers:    resH,
					Body:       res.Values["body"],
				},
			})
		}
		out = append(out, c)
		return nil
	})
	return out, err
}

func list(v any) []any {
	l, _ := v.([]any)
	return l
}

func emptyToNil(v any) any {
	if s, ok := v.(string); ok && s == "" {
		return nil
	}
	return v
}

// HarnessSpec is one parsed spec file of Prism's test harness.
type HarnessSpec struct {
	Test    string
	Spec    string // the OpenAPI document (or Postman collection)
	Server  string
	Command string
	// Expect is the expected curl output; Mode says how the harness compares it:
	// "expect" (exact), "expect-loose" (status and headers), "expect-keysOnly" (JSON keys).
	Expect string
	Mode   string
}

var harnessSections = regexp.MustCompile(`(?i)====(server|test|spec|command|expect|expect-loose|expect-keysOnly)====\r?\n`)

// ParseHarness parses a harness spec file the way test-harness/helpers.ts does.
func ParseHarness(text string) HarnessSpec {
	idx := harnessSections.FindAllStringSubmatchIndex(text, -1)
	sections := map[string]string{}
	for i, m := range idx {
		end := len(text)
		if i+1 < len(idx) {
			end = idx[i+1][0]
		}
		name := strings.ToLower(text[m[2]:m[3]])
		if _, seen := sections[name]; !seen {
			sections[name] = text[m[1]:end]
		}
	}
	h := HarnessSpec{
		Test:    sections["test"],
		Spec:    sections["spec"],
		Server:  sections["server"],
		Command: sections["command"],
	}
	for _, mode := range []string{"expect", "expect-loose", "expect-keysonly"} {
		if v, ok := sections[mode]; ok {
			h.Expect = v
			h.Mode = map[string]string{"expect": "expect", "expect-loose": "expect-loose", "expect-keysonly": "expect-keysOnly"}[mode]
			break
		}
	}
	return h
}

// LoadHarness reads a spec file below testdata/prism/harness.
func LoadHarness(root, file string) (HarnessSpec, error) {
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
	if err != nil {
		return HarnessSpec{}, err
	}
	return ParseHarness(string(b)), nil
}

// MarshalIndent is a helper for test failure messages.
func MarshalIndent(v any) string {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}
