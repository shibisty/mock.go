package google

import (
	"errors"
	"fmt"
	"net/http"

	"mock"
	"mock/internal/jsonv"
)

// Status is an API error (google.rpc.Status) as Google's HTTP/JSON APIs return it
// (AIP-193):
//
//	{
//	  "error": {
//	    "code": 404,
//	    "message": "...",
//	    "status": "NOT_FOUND",
//	    "details": [ { "@type": "type.googleapis.com/google.rpc.ErrorInfo", ... } ]
//	  }
//	}
//
// Status is an error, so handlers can return it.
type Status struct {
	Code    Code
	Message string
	Details []Detail
	// Errors is the "errors" list of the older APIs described by discovery documents
	// (Drive, Gmail, Calendar, YouTube ...), written between "message" and "status".
	Errors []ErrorItem
	// HTTPStatus is the "code" and the status of the response; 0 is Code.HTTPStatus().
	HTTPStatus int
}

// ErrorItem is an entry of the legacy "errors" list.
type ErrorItem struct {
	Message, Domain, Reason, Location, LocationType, ExtendedHelp, SendReport string
}

// Errorf returns a Status with a formatted message.
func Errorf(code Code, format string, args ...any) *Status {
	return &Status{Code: code, Message: fmt.Sprintf(format, args...)}
}

// FromHTTP returns a Status for an HTTP status: its "code" is the HTTP status and its
// "status" the canonical code of it (CodeFromHTTP).
func FromHTTP(status int, message string) *Status {
	return &Status{Code: CodeFromHTTP(status), Message: message, HTTPStatus: status}
}

// With appends details and returns s.
func (s *Status) With(details ...Detail) *Status {
	s.Details = append(s.Details, details...)
	return s
}

// WithErrors appends legacy error items and returns s.
func (s *Status) WithErrors(items ...ErrorItem) *Status {
	s.Errors = append(s.Errors, items...)
	return s
}

func (s *Status) Error() string { return s.Code.String() + ": " + s.Message }

// Status is the HTTP status of the response.
func (s *Status) Status() int {
	if s.HTTPStatus != 0 {
		return s.HTTPStatus
	}
	return s.Code.HTTPStatus()
}

// FromError returns err's Status (errors.As), or an INTERNAL status with err's message.
func FromError(err error) *Status {
	var s *Status
	if errors.As(err, &s) {
		return s
	}
	return &Status{Code: Internal, Message: err.Error()}
}

// Body is the error body: {"error": {"code", "message", "errors", "status", "details"}}.
// Empty members are left out, as the proto3 JSON mapping does.
func (s *Status) Body() *jsonv.Object {
	e := &jsonv.Object{}
	e.Set("code", float64(s.Status()))
	setString(e, "message", s.Message)
	setList(e, "errors", s.Errors, func(it ErrorItem) any {
		return object(func(o *jsonv.Object) {
			setString(o, "message", it.Message)
			setString(o, "domain", it.Domain)
			setString(o, "reason", it.Reason)
			setString(o, "location", it.Location)
			setString(o, "locationType", it.LocationType)
			setString(o, "extendedHelp", it.ExtendedHelp)
			setString(o, "sendReport", it.SendReport)
		})
	})
	e.Set("status", s.Code.String())
	setList(e, "details", s.Details, func(d Detail) any { return detailJSON(d) })
	return jsonv.FromPairs(jsonv.Pair{Key: "error", Value: e})
}

// Response is the error response to r: see JSON for the formatting.
func (s *Status) Response(r *http.Request) *mock.Response {
	return JSON(r, s.Body(), mock.Init{Status: s.Status()})
}

// Error is the response of a Status built from code, message and details.
func Error(r *http.Request, code Code, message string, details ...Detail) *mock.Response {
	return (&Status{Code: code, Message: message, Details: details}).Response(r)
}
