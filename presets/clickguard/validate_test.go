package clickguard

import (
	"fmt"
	"net/http/httptest"
	"strconv"
	"strings"

	"mock/internal/ajv"
	"mock/internal/jsonv"
	"mock/openapi"
)

// validateResponse checks an answer against the document: its status is one the
// operation declares, and a JSON body is valid against that response's schema. It returns
// what is wrong, "" when nothing is.
func validateResponse(ops []*openapi.Operation, c call, rec *httptest.ResponseRecorder) string {
	path := c.path
	if i := strings.IndexByte(path, '?'); i >= 0 {
		path = path[:i]
	}
	var op *openapi.Operation
	for _, o := range ops {
		if strings.EqualFold(o.Method, c.method) && matchTemplate(o.Path, path) {
			op = o
			break
		}
	}
	if op == nil {
		return "no operation"
	}
	code := strconv.Itoa(rec.Code)
	for _, r := range op.Responses {
		if r.Code != code {
			continue
		}
		for _, ct := range r.Contents {
			if ct.MediaType != "application/json" || ct.Schema == nil {
				continue
			}
			data, err := jsonv.Parse(rec.Body.String())
			if err != nil {
				return err.Error()
			}
			root, _ := jsonv.Parse(string(Spec()))
			errs, _, err := ajv.Validate(ct.Schema, data, ajv.Options{Draft: ajv.DraftOf(""), Root: root})
			if err != nil {
				return err.Error()
			}
			if len(errs) > 0 {
				return fmt.Sprintf("%v in %s", errs, rec.Body.String())
			}
		}
		return ""
	}
	return "undeclared status " + code
}

func matchTemplate(template, path string) bool {
	t, p := strings.Split(template, "/"), strings.Split(path, "/")
	if len(t) != len(p) {
		return false
	}
	for i := range t {
		if !strings.Contains(t[i], "{") && t[i] != p[i] {
			return false
		}
	}
	return true
}
