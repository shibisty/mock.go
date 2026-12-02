// Package require is testify's require for stripe-mock's tests: the assertions of
// package assert that stop the test when they fail.
package require

import (
	"testing"

	"mock/presets/stripe/internal/testutil/assert"
)

func stop(t *testing.T, ok bool) {
	t.Helper()
	if !ok {
		t.FailNow()
	}
}

func Equal(t *testing.T, e, a interface{}, m ...interface{}) {
	t.Helper()
	stop(t, assert.Equal(t, e, a, m...))
}
func NotEqual(t *testing.T, e, a interface{}, m ...interface{}) {
	t.Helper()
	stop(t, assert.NotEqual(t, e, a, m...))
}
func Nil(t *testing.T, o interface{}, m ...interface{}) { t.Helper(); stop(t, assert.Nil(t, o, m...)) }
func NotNil(t *testing.T, o interface{}, m ...interface{}) {
	t.Helper()
	stop(t, assert.NotNil(t, o, m...))
}
func NoError(t *testing.T, err error, m ...interface{}) {
	t.Helper()
	stop(t, assert.NoError(t, err, m...))
}
func Error(t *testing.T, err error, m ...interface{}) {
	t.Helper()
	stop(t, assert.Error(t, err, m...))
}
func True(t *testing.T, v bool, m ...interface{})  { t.Helper(); stop(t, assert.True(t, v, m...)) }
func False(t *testing.T, v bool, m ...interface{}) { t.Helper(); stop(t, assert.False(t, v, m...)) }
func Contains(t *testing.T, s, c interface{}, m ...interface{}) {
	t.Helper()
	stop(t, assert.Contains(t, s, c, m...))
}
func NotPanics(t *testing.T, f func(), m ...interface{}) {
	t.Helper()
	stop(t, assert.NotPanics(t, f, m...))
}
func Regexp(t *testing.T, rx, s interface{}, m ...interface{}) {
	t.Helper()
	stop(t, assert.Regexp(t, rx, s, m...))
}
