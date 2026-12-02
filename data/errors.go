package data

import (
	"errors"
	"fmt"
	"strings"

	"mock/internal/jsonv"
)

// OperationErrorCode tells operation errors apart.
type OperationErrorCode string

// Operation error codes.
const (
	UnexpectedError           OperationErrorCode = "UNEXPECTED_ERROR"
	InvalidInitialValues      OperationErrorCode = "INVALID_INITIAL_VALUES"
	StrictQueryWithoutResults OperationErrorCode = "STRICT_QUERY_WITHOUT_RESULTS"
	AsynchronousSchema        OperationErrorCode = "ASYNCHRONOUS_SCHEMA"
)

// OperationError is an error of a collection operation.
type OperationError struct {
	Message string
	Code    OperationErrorCode
	Cause   error
}

func (e *OperationError) Error() string { return e.Message }

// Unwrap returns the cause.
func (e *OperationError) Unwrap() error { return e.Cause }

// RelationErrorCode tells relation errors apart.
type RelationErrorCode string

// Relation error codes.
const (
	RelationNotReady        RelationErrorCode = "RELATION_NOT_READY"
	UnexpectedSetExpression RelationErrorCode = "UNEXPECTED_SET_EXPRESSION"
	InvalidForeignRecord    RelationErrorCode = "INVALID_FOREIGN_RECORD"
	ForbiddenUniqueCreate   RelationErrorCode = "FORBIDDEN_UNIQUE_CREATE"
	ForbiddenUniqueUpdate   RelationErrorCode = "FORBIDDEN_UNIQUE_UPDATE"
)

// RelationErrorDetails describes the relation an error is about.
type RelationErrorDetails struct {
	Path               []string
	OwnerCollection    *Collection
	ForeignCollections []*Collection
	Options            RelationOptions
}

// RelationError is an error of a relation.
type RelationError struct {
	Message string
	Code    RelationErrorCode
	Details RelationErrorDetails
}

func (e *RelationError) Error() string { return e.Message }

// InvariantError is a failed internal assertion (outvariant's InvariantError).
type InvariantError struct{ Message string }

func (e *InvariantError) Error() string { return e.Message }

func invariantf(format string, args ...any) *InvariantError {
	return &InvariantError{Message: formatMessage(format, args...)}
}

func operationf(code OperationErrorCode, format string, args ...any) *OperationError {
	return &OperationError{Message: formatMessage(format, args...), Code: code}
}

// formatMessage is outvariant's format: %s, %d, %i, %j and %o placeholders.
func formatMessage(format string, args ...any) string {
	var b strings.Builder
	n := 0
	for i := 0; i < len(format); i++ {
		c := format[i]
		if c != '%' || i+1 >= len(format) {
			b.WriteByte(c)
			continue
		}
		verb := format[i+1]
		if verb == '%' {
			b.WriteString("%")
			i++
			continue
		}
		if !strings.ContainsRune("sdijo", rune(verb)) || n >= len(args) {
			b.WriteByte(c)
			continue
		}
		arg := args[n]
		n++
		i++
		switch verb {
		case 's':
			b.WriteString(jsString(arg))
		case 'd', 'i':
			b.WriteString(jsonv.NumberString(jsonv.ToNumber(normalize(arg))))
		case 'j', 'o':
			b.WriteString(stringify(normalize(arg)))
		}
	}
	return b.String()
}

func jsString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []string:
		return strings.Join(x, ",")
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = jsString(e)
		}
		return strings.Join(parts, ",")
	case fmt.Stringer:
		return x.String()
	}
	n := normalize(v)
	if _, ok := n.(*Object); ok {
		return "[object Object]"
	}
	return jsonv.ToString(n)
}

// failure is how errors travel out of hooks and nested operations: they are thrown
// (panicked) and caught at the public API.
type failure struct{ err error }

func throw(err error) { panic(failure{err}) }

// catch turns a thrown library error into a returned one; other panics go on.
func catch(err *error) {
	r := recover()
	if r == nil {
		return
	}
	switch x := r.(type) {
	case failure:
		*err = x.err
	case *OperationError:
		*err = x
	case *RelationError:
		*err = x
	case *InvariantError:
		*err = x
	case *TypeError:
		*err = x
	case *RangeError:
		*err = x
	case *Error:
		*err = x
	default:
		if e, ok := r.(error); ok {
			var oe *OperationError
			var re *RelationError
			if errors.As(e, &oe) || errors.As(e, &re) {
				*err = e
				return
			}
		}
		panic(r)
	}
}
