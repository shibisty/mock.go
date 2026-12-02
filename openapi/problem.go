package openapi

import (
	"math"

	"mock/internal/jsonv"
)

// ProblemError is Prism's ProblemJsonError: an error answered as application/problem+json.
type ProblemError struct {
	Type       string // full type URL
	Title      string
	Status     int
	Detail     string
	Additional *jsonv.Object // extra members of the problem document (validation, headers)
	Headers    [][2]string   // extra response headers
}

func (e *ProblemError) Error() string { return e.Type + ": " + e.Title }

type problemTemplate struct {
	typ, title string
	status     int
}

// Problem templates of prism-http (mocker/errors.ts, router/errors.ts).
var (
	tplUnprocessableEntity = problemTemplate{"UNPROCESSABLE_ENTITY", "Invalid request", 422}
	tplNotAcceptable       = problemTemplate{"NOT_ACCEPTABLE", "The server cannot produce a representation for your accept header", 406}
	tplNotFound            = problemTemplate{"NOT_FOUND", "The server cannot find the requested content", 404}
	tplNoResponseDefined   = problemTemplate{"NO_RESPONSE_RESPONSE_DEFINED", "No response defined for the selected operation", 500}
	tplUnauthorized        = problemTemplate{"UNAUTHORIZED", "Invalid security scheme used", 401}
	tplViolations          = problemTemplate{"VIOLATIONS", "Request/Response not valid", 500}
	tplInvalidContentType  = problemTemplate{"INVALID_CONTENT_TYPE", "Invalid content type", 415}
	tplSchemaTooComplex    = problemTemplate{"SCHEMA_TOO_COMPLEX", "Schema too complex", 500}

	tplNoResourceProvided  = problemTemplate{"NO_RESOURCE_PROVIDED_ERROR", "Route not resolved, no resource provided", 404}
	tplNoPathMatched       = problemTemplate{"NO_PATH_MATCHED_ERROR", "Route not resolved, no path matched", 404}
	tplNoServerMatched     = problemTemplate{"NO_SERVER_MATCHED_ERROR", "Route not resolved, no server matched", 404}
	tplNoMethodMatched     = problemTemplate{"NO_METHOD_MATCHED_ERROR", "Route resolved, but no method matched", 405}
	tplNoServerConfigGiven = problemTemplate{"NO_SERVER_CONFIGURATION_PROVIDED_ERROR", "Route not resolved, no server configuration provided", 404}
)

const problemTypePrefix = "https://stoplight.io/prism/errors#"

func problem(t problemTemplate, detail string) *ProblemError {
	return &ProblemError{Type: problemTypePrefix + t.typ, Title: t.title, Status: t.status, Detail: detail}
}

// problemDocument is ProblemJsonError.toProblemJson for any error.
func problemDocument(err error) (*jsonv.Object, int, [][2]string) {
	doc := jsonv.NewObject()
	switch e := err.(type) {
	case *ProblemError:
		doc.Set("type", e.Type)
		doc.Set("title", e.Title)
		doc.Set("status", float64(e.Status))
		doc.Set("detail", e.Detail)
		if e.Additional != nil {
			doc.Assign(e.Additional)
		}
		return doc, e.Status, e.Headers
	case *namedError:
		doc.Set("type", e.name)
		doc.Set("title", e.message)
		status := e.status
		if status == 0 {
			status = 500
		}
		doc.Set("status", float64(status))
		doc.Set("detail", e.detail)
		return doc, status, nil
	}
	doc.Set("type", problemTypePrefix+"UNKNOWN")
	doc.Set("title", err.Error())
	doc.Set("status", 500.0)
	doc.Set("detail", "")
	return doc, 500, nil
}

// namedError is a JavaScript error whose name is not "Error" (TypeError, or an error with
// a type URL as its name).
type namedError struct {
	name, message, detail string
	status                int
}

func (e *namedError) Error() string { return e.name + ": " + e.message }

func nan() float64    { return math.NaN() }
func posInf() float64 { return math.Inf(1) }
func negInf() float64 { return math.Inf(-1) }
