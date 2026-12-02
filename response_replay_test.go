package mock

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"mock/internal/fixture"
)

func init() {
	for _, fn := range []string{"text", "json", "xml", "html", "arrayBuffer", "formData"} {
		callReplayers["http/http-response.HttpResponse."+fn] = replayHttpResponse
	}
}

// jsStringify is JSON.stringify for a recorded JavaScript value; ok is false for
// undefined (and for values JSON cannot carry, which the recordings do not hold).
func jsStringify(v any) (string, bool) {
	switch x := v.(type) {
	case nil:
		return "null", true
	case bool:
		return strconv.FormatBool(x), true
	case string:
		s, _ := jsonStringify(x)
		return s, true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return "null", true
		}
		return jsNumberString(x), true
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			s, ok := jsStringify(e)
			if !ok {
				s = "null"
			}
			parts[i] = s
		}
		return "[" + strings.Join(parts, ",") + "]", true
	case *fixture.Object:
		var parts []string
		for _, k := range x.Keys {
			s, ok := jsStringify(x.Values[k])
			if !ok {
				continue
			}
			key, _ := jsonStringify(k)
			parts = append(parts, key+":"+s)
		}
		return "{" + strings.Join(parts, ",") + "}", true
	case fixture.Undefined:
		return "", false
	}
	return "", false
}

// jsNumberString is Number.prototype.toString() for finite numbers.
func jsNumberString(f float64) string {
	if f == 0 {
		return "0"
	}
	if f < 0 {
		return "-" + jsNumberString(-f)
	}
	// Shortest digits and the decimal exponent n (value = 0.d1d2... × 10^n).
	s := strconv.FormatFloat(f, 'e', -1, 64)
	mant, exp, _ := strings.Cut(s, "e")
	digits := strings.Replace(mant, ".", "", 1)
	e, _ := strconv.Atoi(exp)
	n := e + 1
	k := len(digits)
	switch {
	case k <= n && n <= 21:
		return digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		return digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		return "0." + strings.Repeat("0", -n) + digits
	}
	sign := "+"
	if n-1 < 0 {
		sign = "-"
	}
	expAbs := n - 1
	if expAbs < 0 {
		expAbs = -expAbs
	}
	if k == 1 {
		return digits + "e" + sign + strconv.Itoa(expAbs)
	}
	return digits[:1] + "." + digits[1:] + "e" + sign + strconv.Itoa(expAbs)
}

// recordedInit converts the init argument of a recorded HttpResponse call.
func recordedInit(v any) []Init {
	o, ok := v.(*fixture.Object)
	if !ok {
		return nil
	}
	var in Init
	if s, ok := o.Values["status"].(float64); ok {
		in.Status = int(s)
	}
	if s, ok := o.Values["statusText"].(string); ok {
		in.StatusText = s
	}
	if s, ok := o.Values["type"].(string); ok {
		in.Type = s
	}
	in.Header = http.Header{}
	switch h := o.Values["headers"].(type) {
	case *fixture.Object:
		for _, k := range h.Keys {
			in.Header.Add(k, fmt.Sprint(h.Values[k]))
		}
	case fixture.Headers:
		for _, kv := range h {
			in.Header.Add(kv[0], kv[1])
		}
	}
	return []Init{in}
}

var undiciBoundary = regexp.MustCompile(`----formdata-undici-0\d{11}`)

func replayHttpResponse(c fixture.Call) error {
	var init []Init
	if len(c.Args) > 1 {
		init = recordedInit(c.Args[1])
	}
	var body any
	if len(c.Args) > 0 {
		body = c.Args[0]
	}
	var got *Response
	switch c.Fn {
	case "HttpResponse.text":
		s, _ := body.(string)
		got = Text(s, init...)
	case "HttpResponse.xml":
		s, _ := body.(string)
		got = XML(s, init...)
	case "HttpResponse.html":
		s, _ := body.(string)
		got = HTML(s, init...)
	case "HttpResponse.arrayBuffer":
		b, _ := body.([]byte)
		got = Bytes(b, init...)
	case "HttpResponse.json":
		s, ok := jsStringify(body)
		if !ok {
			return nil // a stream or undefined: not representable in Go
		}
		got = JSON(rawJSON(s), init...)
	case "HttpResponse.formData":
		form := &FormData{}
		if fd, ok := body.(fixture.FormData); ok {
			for _, f := range fd {
				if s, ok := f.Value.(string); ok {
					form.Append(f.Name, s)
				}
			}
		}
		got = FormDataResponse(form, init...)
	}
	res := c.Result.(*fixture.Response)
	if res.Body == "[object SharedArrayBuffer]" {
		return nil // undici does not take a SharedArrayBuffer body; Go has no such thing
	}
	wantHeaders := make([][2]string, len(res.Headers))
	for i, h := range res.Headers {
		wantHeaders[i] = [2]string{h[0], h[1]}
	}
	wantBody := ""
	switch b := res.Body.(type) {
	case string:
		wantBody = b
	case []byte:
		wantBody = string(b)
	}
	gotDesc := fmt.Sprintf("%d %q %s %v %q", got.Status, got.StatusText, got.Type, fetchHeaderEntries(got.Header), string(got.Body))
	wantDesc := fmt.Sprintf("%d %q %s %v %q", res.Status, res.StatusText, res.Type, wantHeaders, wantBody)
	gotDesc = undiciBoundary.ReplaceAllString(gotDesc, "----formdata-undici-000000000001")
	if gotDesc != wantDesc {
		return fmt.Errorf("\n  got  %s\n  want %s", gotDesc, wantDesc)
	}
	return nil
}

func rawJSON(s string) json.RawMessage { return json.RawMessage(s) }
