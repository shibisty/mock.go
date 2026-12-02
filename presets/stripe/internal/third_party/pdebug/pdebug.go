// Package pdebug is github.com/lestrrat-go/pdebug with debugging compiled out (as in
// stripe-mock's builds, where the pdebug build tag is never set).
package pdebug

// Enabled is false: the traces are never printed.
const Enabled = false

// Guard ends a traced section.
type Guard struct{}

// BindError records an error (no-op).
func (Guard) BindError(*error) Guard { return Guard{} }

// End ends the section (no-op).
func (Guard) End() {}

// Marker starts a traced section (no-op).
func Marker(string, ...interface{}) Guard { return Guard{} }

// IPrintf traces with indentation (no-op).
func IPrintf(string, ...interface{}) Guard { return Guard{} }

// Printf traces (no-op).
func Printf(string, ...interface{}) {}

// IRelease ends an indented section with a message (no-op).
func (Guard) IRelease(string, ...interface{}) {}
