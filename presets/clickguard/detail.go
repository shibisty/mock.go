package clickguard

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"mock/openapi"
)

// fieldDetail is one item of FastAPI's 422 {"detail": [...]} (pydantic 2's errors).
type fieldDetail struct {
	Type  string         `json:"type"`
	Loc   []any          `json:"loc"`
	Msg   string         `json:"msg"`
	Input any            `json:"input"`
	Ctx   map[string]any `json:"ctx,omitempty"`
}

var (
	patternRe  = regexp.MustCompile(`must match pattern "(.*)"$`)
	limitRe    = regexp.MustCompile(`must be ([<>]=?) (-?[0-9.]+)$`)
	lengthRe   = regexp.MustCompile(`must NOT have (more|fewer) than (\d+) characters$`)
	requiredRe = regexp.MustCompile(`must have required property '([^']*)'$`)
	enumRe     = regexp.MustCompile(`must be equal to one of the allowed values: (.*)$`)
)

// requestViolations turns the request violations Prism reported (its sl-violations
// header) into FastAPI's detail items; none when the request had none in its parameters.
func requestViolations(header string, r *http.Request, ops []*openapi.Operation) []fieldDetail {
	var violations []struct {
		Location []any `json:"location"`
		Code     any   `json:"code"`
		Message  string
	}
	if json.Unmarshal([]byte(header), &violations) != nil {
		return nil
	}
	var out []fieldDetail
	seen := map[string]bool{}
	for _, v := range violations {
		if len(v.Location) < 2 || v.Location[0] != "request" {
			continue
		}
		in, _ := v.Location[1].(string)
		var name string
		if len(v.Location) >= 3 {
			name, _ = v.Location[2].(string)
		} else if m := requiredRe.FindStringSubmatch(v.Message); m != nil {
			name = m[1] // a missing parameter: ["request", "query"], "must have required property 'zip'"
		} else {
			continue
		}
		// An optional parameter is anyOf [its schema, null]: pydantic reports the first
		// failure only, not the null branch or the anyOf itself.
		if seen[in+"\x00"+name] {
			continue
		}
		if in != "query" && in != "path" && in != "header" {
			continue
		}
		var input any
		switch in {
		case "query":
			if vs, ok := r.URL.Query()[name]; ok {
				input = vs[0]
			}
		case "path":
			input = pathValue(ops, r.URL.Path, name)
		case "header":
			input = r.Header.Get(name)
		}
		seen[in+"\x00"+name] = true
		out = append(out, pydanticError(in, name, input, v.Code, v.Message))
	}
	return out
}

// pydanticError is the error pydantic 2 reports for what Prism found (its code and
// message), in FastAPI's words.
func pydanticError(in, name string, input any, code any, message string) fieldDetail {
	d := fieldDetail{Loc: []any{in, name}, Input: input}
	c, _ := code.(string)
	switch {
	case c == "required":
		d.Type, d.Msg, d.Input = "missing", "Field required", nil
	case c == "pattern":
		p := ""
		if m := patternRe.FindStringSubmatch(message); m != nil {
			p = m[1]
		}
		d.Type, d.Msg, d.Ctx = "string_pattern_mismatch", "String should match pattern '"+p+"'", map[string]any{"pattern": p}
	case c == "maximum" || c == "minimum" || c == "exclusiveMaximum" || c == "exclusiveMinimum":
		op, n := "", ""
		if m := limitRe.FindStringSubmatch(message); m != nil {
			op, n = m[1], m[2]
		}
		var num any = n
		if i, err := strconv.Atoi(n); err == nil {
			num = i
		}
		switch op {
		case "<=":
			d.Type, d.Msg, d.Ctx = "less_than_equal", "Input should be less than or equal to "+n, map[string]any{"le": num}
		case "<":
			d.Type, d.Msg, d.Ctx = "less_than", "Input should be less than "+n, map[string]any{"lt": num}
		case ">=":
			d.Type, d.Msg, d.Ctx = "greater_than_equal", "Input should be greater than or equal to "+n, map[string]any{"ge": num}
		default:
			d.Type, d.Msg, d.Ctx = "greater_than", "Input should be greater than "+n, map[string]any{"gt": num}
		}
	case c == "maxLength" || c == "minLength":
		if m := lengthRe.FindStringSubmatch(message); m != nil {
			n, _ := strconv.Atoi(m[2])
			if m[1] == "more" {
				d.Type, d.Msg, d.Ctx = "string_too_long", "String should have at most "+m[2]+" characters", map[string]any{"max_length": n}
			} else {
				d.Type, d.Msg, d.Ctx = "string_too_short", "String should have at least "+m[2]+" characters", map[string]any{"min_length": n}
			}
		}
	case c == "enum":
		if m := enumRe.FindStringSubmatch(message); m != nil {
			vals := strings.Split(m[1], ", ")
			quoted := make([]string, len(vals))
			for i, v := range vals {
				quoted[i] = "'" + strings.Trim(v, `"`) + "'"
			}
			expected := strings.Join(quoted, ", ")
			if len(quoted) > 1 {
				expected = strings.Join(quoted[:len(quoted)-1], ", ") + " or " + quoted[len(quoted)-1]
			}
			d.Type, d.Msg, d.Ctx = "enum", "Input should be "+expected, map[string]any{"expected": expected}
		}
	case c == "type" && strings.HasSuffix(message, "must be integer"):
		d.Type, d.Msg = "int_parsing", "Input should be a valid integer, unable to parse string as an integer"
	case c == "type" && strings.HasSuffix(message, "must be boolean"):
		d.Type, d.Msg = "bool_parsing", "Input should be a valid boolean, unable to interpret input"
	case c == "format" && strings.Contains(message, `"date"`):
		d.Type, d.Msg = "date_from_datetime_parsing", "Input should be a valid date or datetime, invalid character in year"
	}
	if d.Type == "" {
		d.Type, d.Msg = "value_error", message
	}
	return d
}

// pathValue is the value of path parameter name in path, by the operation whose
// template matches it.
func pathValue(ops []*openapi.Operation, path, name string) any {
	segs := strings.Split(path, "/")
	for _, op := range ops {
		tsegs := strings.Split(op.Path, "/")
		if len(tsegs) != len(segs) {
			continue
		}
		var value any
		matched := true
		for i, t := range tsegs {
			open := strings.Index(t, "{")
			if open < 0 {
				if t != segs[i] {
					matched = false
					break
				}
				continue
			}
			end := strings.Index(t, "}")
			prefix, suffix := t[:open], t[end+1:]
			s := segs[i]
			if !strings.HasPrefix(s, prefix) || !strings.HasSuffix(s, suffix) || len(s) < len(prefix)+len(suffix) {
				matched = false
				break
			}
			if t[open+1:end] == name {
				value = s[len(prefix) : len(s)-len(suffix)]
			}
		}
		if matched && value != nil {
			return value
		}
	}
	return nil
}
