// Package assert is the part of github.com/stretchr/testify/assert (the 2015 version
// vendored by stripe-mock) that stripe-mock's tests use, with the same semantics.
package assert

import (
	"fmt"
	"reflect"
	"regexp"
	"strings"
)

// TestingT is the part of *testing.T the assertions use.
type TestingT interface {
	Errorf(format string, args ...interface{})
}

type helper interface{ Helper() }

// Fail reports a failure.
func Fail(t TestingT, failure string, msgAndArgs ...interface{}) bool {
	if h, ok := t.(helper); ok {
		h.Helper()
	}
	msg := ""
	if len(msgAndArgs) == 1 {
		msg = fmt.Sprint(msgAndArgs[0])
	} else if len(msgAndArgs) > 1 {
		msg = fmt.Sprintf(msgAndArgs[0].(string), msgAndArgs[1:]...)
	}
	if msg != "" {
		t.Errorf("%s\n\tMessages:\t%s", failure, msg)
	} else {
		t.Errorf("%s", failure)
	}
	return false
}

// ObjectsAreEqual is reflect.DeepEqual, with nil only equal to nil.
func ObjectsAreEqual(expected, actual interface{}) bool {
	if expected == nil || actual == nil {
		return expected == actual
	}
	return reflect.DeepEqual(expected, actual)
}

// Equal asserts ObjectsAreEqual.
func Equal(t TestingT, expected, actual interface{}, msgAndArgs ...interface{}) bool {
	if !ObjectsAreEqual(expected, actual) {
		return Fail(t, fmt.Sprintf("Not equal: %#v (expected)\n\t\t!= %#v (actual)", expected, actual), msgAndArgs...)
	}
	return true
}

// NotEqual asserts !ObjectsAreEqual.
func NotEqual(t TestingT, expected, actual interface{}, msgAndArgs ...interface{}) bool {
	if ObjectsAreEqual(expected, actual) {
		return Fail(t, fmt.Sprintf("Should not be: %#v\n", actual), msgAndArgs...)
	}
	return true
}

func isNil(object interface{}) bool {
	if object == nil {
		return true
	}
	value := reflect.ValueOf(object)
	kind := value.Kind()
	return kind >= reflect.Chan && kind <= reflect.Slice && value.IsNil()
}

// Nil asserts that object is nil.
func Nil(t TestingT, object interface{}, msgAndArgs ...interface{}) bool {
	if isNil(object) {
		return true
	}
	return Fail(t, fmt.Sprintf("Expected nil, but got: %#v", object), msgAndArgs...)
}

// NotNil asserts that object is not nil.
func NotNil(t TestingT, object interface{}, msgAndArgs ...interface{}) bool {
	if !isNil(object) {
		return true
	}
	return Fail(t, "Expected not to be nil.", msgAndArgs...)
}

// NoError asserts err == nil.
func NoError(t TestingT, err error, msgAndArgs ...interface{}) bool {
	if isNil(err) {
		return true
	}
	return Fail(t, fmt.Sprintf("No error is expected but got %v", err), msgAndArgs...)
}

// Error asserts err != nil.
func Error(t TestingT, err error, msgAndArgs ...interface{}) bool {
	if isNil(err) {
		return Fail(t, "An error is expected but got nil.", msgAndArgs...)
	}
	return true
}

// True asserts value.
func True(t TestingT, value bool, msgAndArgs ...interface{}) bool {
	if !value {
		return Fail(t, "Should be true", msgAndArgs...)
	}
	return true
}

// False asserts !value.
func False(t TestingT, value bool, msgAndArgs ...interface{}) bool {
	if value {
		return Fail(t, "Should be false", msgAndArgs...)
	}
	return true
}

func includeElement(list interface{}, element interface{}) (ok, found bool) {
	listValue := reflect.ValueOf(list)
	elementValue := reflect.ValueOf(element)
	defer func() {
		if e := recover(); e != nil {
			ok, found = false, false
		}
	}()
	if reflect.TypeOf(list).Kind() == reflect.String {
		return true, strings.Contains(listValue.String(), elementValue.String())
	}
	for i := 0; i < listValue.Len(); i++ {
		if ObjectsAreEqual(listValue.Index(i).Interface(), element) {
			return true, true
		}
	}
	return true, false
}

// Contains asserts that a string contains a substring or a list an element.
func Contains(t TestingT, s, contains interface{}, msgAndArgs ...interface{}) bool {
	ok, found := includeElement(s, contains)
	if !ok {
		return Fail(t, fmt.Sprintf("\"%s\" could not be applied builtin len()", s), msgAndArgs...)
	}
	if !found {
		return Fail(t, fmt.Sprintf("\"%s\" does not contain \"%s\"", s, contains), msgAndArgs...)
	}
	return true
}

// NotPanics asserts that f does not panic.
func NotPanics(t TestingT, f func(), msgAndArgs ...interface{}) bool {
	panicked, value := func() (p bool, v interface{}) {
		defer func() {
			if v = recover(); v != nil {
				p = true
			}
		}()
		f()
		return
	}()
	if panicked {
		return Fail(t, fmt.Sprintf("func should not panic\n\r\tPanic value:\t%v", value), msgAndArgs...)
	}
	return true
}

// Regexp asserts that str matches rx (a *regexp.Regexp or a pattern).
func Regexp(t TestingT, rx interface{}, str interface{}, msgAndArgs ...interface{}) bool {
	var r *regexp.Regexp
	if rr, ok := rx.(*regexp.Regexp); ok {
		r = rr
	} else {
		r = regexp.MustCompile(fmt.Sprint(rx))
	}
	if !r.MatchString(fmt.Sprint(str)) {
		return Fail(t, fmt.Sprintf("Expect \"%v\" to match \"%v\"", str, rx), msgAndArgs...)
	}
	return true
}
