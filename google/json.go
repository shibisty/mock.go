package google

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"

	"mock"
	"mock/internal/jsonv"
)

// JSON is a JSON response the way Google's API front end writes it: indented with two
// spaces and ending with a newline unless the request has prettyPrint=false (as the
// client libraries send), then compact; Content-Type "application/json; charset=UTF-8"
// and "Vary: Origin", "Vary: X-Origin", "Vary: Referer". body is a *jsonv.Object, a value
// encoding/json can write, or json.RawMessage.
func JSON(r *http.Request, body any, init ...mock.Init) *mock.Response {
	text, err := marshal(body)
	if err != nil {
		panic(fmt.Sprintf("google: JSON: %v", err))
	}
	if PrettyPrint(r) {
		var b bytes.Buffer
		_ = json.Indent(&b, []byte(text), "", "  ")
		text = b.String() + "\n"
	}
	in := mock.Init{}
	if len(init) > 0 {
		in = init[0]
	}
	h := http.Header{}
	for k, v := range in.Header {
		h[http.CanonicalHeaderKey(k)] = append([]string(nil), v...)
	}
	if h.Get("Content-Type") == "" {
		h.Set("Content-Type", "application/json; charset=UTF-8")
	}
	if len(h.Values("Vary")) == 0 {
		h["Vary"] = []string{"Origin", "X-Origin", "Referer"}
	}
	in.Header = h
	return mock.NewResponse(text, in)
}

// PrettyPrint reports whether the response to r is indented: the prettyPrint system
// parameter ("prettyPrint" or "$prettyPrint" in the query) defaults to true.
func PrettyPrint(r *http.Request) bool {
	if r == nil {
		return true
	}
	q := r.URL.Query()
	for _, k := range []string{"prettyPrint", "$prettyPrint"} {
		if v, ok := q[k]; ok && len(v) > 0 {
			return v[0] != "false"
		}
	}
	return true
}

func marshal(v any) (string, error) {
	switch x := v.(type) {
	case json.RawMessage:
		var b bytes.Buffer
		if err := json.Compact(&b, x); err != nil {
			return "", err
		}
		return b.String(), nil
	case *jsonv.Object, []any:
		if s, ok := jsonv.Stringify(x); ok {
			return s, nil
		}
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return string(bytes.TrimSuffix(b.Bytes(), []byte("\n"))), nil
}
