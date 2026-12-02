package google

import "net/http"

// Code is a canonical error code (google.rpc.Code, google/rpc/code.proto).
type Code int

// The canonical codes.
const (
	OK                 Code = 0
	Canceled           Code = 1
	Unknown            Code = 2
	InvalidArgument    Code = 3
	DeadlineExceeded   Code = 4
	NotFound           Code = 5
	AlreadyExists      Code = 6
	PermissionDenied   Code = 7
	ResourceExhausted  Code = 8
	FailedPrecondition Code = 9
	Aborted            Code = 10
	OutOfRange         Code = 11
	Unimplemented      Code = 12
	Internal           Code = 13
	Unavailable        Code = 14
	DataLoss           Code = 15
	Unauthenticated    Code = 16
)

var codeNames = [...]string{"OK", "CANCELLED", "UNKNOWN", "INVALID_ARGUMENT", "DEADLINE_EXCEEDED", "NOT_FOUND",
	"ALREADY_EXISTS", "PERMISSION_DENIED", "RESOURCE_EXHAUSTED", "FAILED_PRECONDITION", "ABORTED", "OUT_OF_RANGE",
	"UNIMPLEMENTED", "INTERNAL", "UNAVAILABLE", "DATA_LOSS", "UNAUTHENTICATED"}

// String is the enum name used in the "status" field: "NOT_FOUND", "CANCELLED", ... An
// unknown code is "UNKNOWN".
func (c Code) String() string {
	if c < 0 || int(c) >= len(codeNames) {
		return "UNKNOWN"
	}
	return codeNames[c]
}

// ParseCode returns the code of an enum name.
func ParseCode(name string) (Code, bool) {
	for i, n := range codeNames {
		if n == name {
			return Code(i), true
		}
	}
	return Unknown, false
}

// gRPCToHTTP is Google's canonical mapping of codes to HTTP statuses (gapic-showcase,
// util/genrest/resttools/error_response.go, after go/http-canonical-mapping).
var gRPCToHTTP = map[Code]int{
	OK:                 http.StatusOK,
	Canceled:           499,
	Unknown:            http.StatusInternalServerError,
	InvalidArgument:    http.StatusBadRequest,
	DeadlineExceeded:   http.StatusGatewayTimeout,
	NotFound:           http.StatusNotFound,
	AlreadyExists:      http.StatusConflict,
	PermissionDenied:   http.StatusForbidden,
	Unauthenticated:    http.StatusUnauthorized,
	ResourceExhausted:  http.StatusTooManyRequests,
	FailedPrecondition: http.StatusBadRequest,
	Aborted:            http.StatusConflict,
	OutOfRange:         http.StatusBadRequest,
	Unimplemented:      http.StatusNotImplemented,
	Internal:           http.StatusInternalServerError,
	Unavailable:        http.StatusServiceUnavailable,
	DataLoss:           http.StatusInternalServerError,
}

// httpToGRPC holds the statuses the canonical mapping names; the rest map by range. It is
// not the inverse of gRPCToHTTP.
var httpToGRPC = map[int]Code{
	http.StatusBadRequest:                   InvalidArgument,
	http.StatusUnauthorized:                 Unauthenticated,
	http.StatusForbidden:                    PermissionDenied,
	http.StatusNotFound:                     NotFound,
	http.StatusConflict:                     Aborted,
	http.StatusRequestedRangeNotSatisfiable: OutOfRange,
	http.StatusTooManyRequests:              ResourceExhausted,
	499:                                     Canceled,
	http.StatusNotImplemented:               Unimplemented,
	http.StatusServiceUnavailable:           Unavailable,
	http.StatusGatewayTimeout:               DeadlineExceeded,
}

// HTTPStatus is the canonical HTTP status of the code (500 for an unknown code).
func (c Code) HTTPStatus() int {
	if s, ok := gRPCToHTTP[c]; ok {
		return s
	}
	return http.StatusInternalServerError
}

// CodeFromHTTP is the canonical code of an HTTP status: the named statuses, then 2xx OK,
// 3xx UNKNOWN, 4xx FAILED_PRECONDITION, 5xx INTERNAL, anything else UNKNOWN.
func CodeFromHTTP(status int) Code {
	if c, ok := httpToGRPC[status]; ok {
		return c
	}
	switch {
	case status >= 200 && status < 300:
		return OK
	case status >= 400 && status < 500:
		return FailedPrecondition
	case status >= 500 && status < 600:
		return Internal
	}
	return Unknown
}
