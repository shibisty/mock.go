// Package errors is the part of github.com/pkg/errors that the lestrrat-go libraries use:
// New, Errorf, Wrap and Wrapf, with the same messages ("message: cause").
package errors

import "fmt"

type withMessage struct {
	msg   string
	cause error
}

func (w *withMessage) Error() string { return w.msg + ": " + w.cause.Error() }
func (w *withMessage) Cause() error  { return w.cause }
func (w *withMessage) Unwrap() error { return w.cause }

// New returns an error with the message.
func New(message string) error { return fmt.Errorf("%s", message) }

// Errorf returns a formatted error.
func Errorf(format string, args ...interface{}) error { return fmt.Errorf(format, args...) }

// Wrap annotates err with a message; nil stays nil.
func Wrap(err error, message string) error {
	if err == nil {
		return nil
	}
	return &withMessage{message, err}
}

// Wrapf annotates err with a formatted message; nil stays nil.
func Wrapf(err error, format string, args ...interface{}) error {
	if err == nil {
		return nil
	}
	return &withMessage{fmt.Sprintf(format, args...), err}
}
