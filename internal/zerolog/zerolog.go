// Package zerolog is the part of github.com/rs/zerolog's API that toxiproxy uses, writing
// the same JSON lines ({"level":"info",...,"message":"..."}).
package zerolog

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime"
	"strconv"
	"sync"
	"time"
)

// Level is a log level.
type Level int8

// The levels.
const (
	DebugLevel Level = iota
	InfoLevel
	WarnLevel
	ErrorLevel
	FatalLevel
	PanicLevel
	NoLevel
	Disabled
	TraceLevel Level = -1
)

func (l Level) String() string {
	switch l {
	case TraceLevel:
		return "trace"
	case DebugLevel:
		return "debug"
	case InfoLevel:
		return "info"
	case WarnLevel:
		return "warn"
	case ErrorLevel:
		return "error"
	case FatalLevel:
		return "fatal"
	case PanicLevel:
		return "panic"
	case Disabled:
		return "disabled"
	}
	return ""
}

// ParseLevel parses a level name ("" is NoLevel).
func ParseLevel(s string) (Level, error) {
	for l := TraceLevel; l <= Disabled; l++ {
		if l.String() == s {
			return l, nil
		}
	}
	if s == "" {
		return NoLevel, nil
	}
	return NoLevel, fmt.Errorf("Unknown Level String: '%s', defaulting to NoLevel", s)
}

// Logger writes JSON lines. The zero value and Nop() write nothing.
type Logger struct {
	w       *syncWriter
	level   Level
	context []byte
	caller  bool
	stamp   bool
}

type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

// New returns a logger writing to w. As with zerolog's default global level, trace events
// are left out unless Level(TraceLevel) is set.
func New(w io.Writer) Logger {
	if w == nil {
		w = io.Discard
	}
	return Logger{w: &syncWriter{w: w}, level: DebugLevel}
}

// Nop returns a disabled logger.
func Nop() Logger { return Logger{level: Disabled} }

// Level returns a copy of l with a minimum level.
func (l Logger) Level(lvl Level) Logger {
	l.level = lvl
	return l
}

// With starts a child logger's context.
func (l Logger) With() Context { return Context{l: l} }

func (l *Logger) newEvent(lvl Level) *Event {
	if l == nil || l.w == nil || l.level == Disabled || lvl < l.level {
		return nil
	}
	e := &Event{l: l, level: lvl}
	e.buf.WriteString(`{"level":"` + lvl.String() + `"`)
	e.buf.Write(l.context)
	return e
}

// Trace starts a trace event.
func (l *Logger) Trace() *Event { return l.newEvent(TraceLevel) }

// Debug starts a debug event.
func (l *Logger) Debug() *Event { return l.newEvent(DebugLevel) }

// Info starts an info event.
func (l *Logger) Info() *Event { return l.newEvent(InfoLevel) }

// Warn starts a warning event.
func (l *Logger) Warn() *Event { return l.newEvent(WarnLevel) }

// Error starts an error event.
func (l *Logger) Error() *Event { return l.newEvent(ErrorLevel) }

// Fatal starts a fatal event: Msg exits.
func (l *Logger) Fatal() *Event { return l.newEvent(FatalLevel) }

// Err starts an error event with err, or an info event for nil.
func (l *Logger) Err(err error) *Event {
	if err != nil {
		return l.Error().Err(err)
	}
	return l.Info()
}

type ctxKey struct{}

// WithContext returns ctx with the logger.
func (l Logger) WithContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, ctxKey{}, &l)
}

var disabled = Nop()

// Ctx returns the logger of ctx, or a disabled one.
func Ctx(ctx context.Context) *Logger {
	if ctx != nil {
		if l, ok := ctx.Value(ctxKey{}).(*Logger); ok {
			return l
		}
	}
	d := disabled
	return &d
}

// Context builds a child logger.
type Context struct{ l Logger }

func (c Context) add(k string, v []byte) Context {
	ctx := append([]byte(nil), c.l.context...)
	ctx = append(ctx, ',')
	ctx = appendString(ctx, k)
	ctx = append(ctx, ':')
	c.l.context = append(ctx, v...)
	return c
}

// Str adds a string field.
func (c Context) Str(k, v string) Context { return c.add(k, appendString(nil, v)) }

// Int adds an int field.
func (c Context) Int(k string, v int) Context { return c.add(k, strconv.AppendInt(nil, int64(v), 10)) }

// Caller adds the caller of each event.
func (c Context) Caller() Context {
	c.l.caller = true
	return c
}

// Timestamp adds the time of each event.
func (c Context) Timestamp() Context {
	c.l.stamp = true
	return c
}

// Logger returns the child logger.
func (c Context) Logger() Logger { return c.l }

// Event is a log line being built; methods on a nil Event do nothing.
type Event struct {
	l     *Logger
	level Level
	buf   bytes.Buffer
}

func (e *Event) key(k string) {
	e.buf.WriteByte(',')
	e.buf.Write(appendString(nil, k))
	e.buf.WriteByte(':')
}

// Str adds a string.
func (e *Event) Str(k, v string) *Event {
	if e != nil {
		e.key(k)
		e.buf.Write(appendString(nil, v))
	}
	return e
}

// Int adds an int.
func (e *Event) Int(k string, v int) *Event { return e.Int64(k, int64(v)) }

// Int64 adds an int64.
func (e *Event) Int64(k string, v int64) *Event {
	if e != nil {
		e.key(k)
		e.buf.WriteString(strconv.FormatInt(v, 10))
	}
	return e
}

// Float32 adds a float32.
func (e *Event) Float32(k string, v float32) *Event {
	if e != nil {
		e.key(k)
		e.buf.WriteString(strconv.FormatFloat(float64(v), 'f', -1, 32))
	}
	return e
}

// Bool adds a bool.
func (e *Event) Bool(k string, v bool) *Event {
	if e != nil {
		e.key(k)
		e.buf.WriteString(strconv.FormatBool(v))
	}
	return e
}

// Err adds the "error" field.
func (e *Event) Err(err error) *Event {
	if e != nil && err != nil {
		e.Str("error", err.Error())
	}
	return e
}

// Dur adds a duration in milliseconds.
func (e *Event) Dur(k string, d time.Duration) *Event {
	if e != nil {
		e.key(k)
		e.buf.WriteString(strconv.FormatFloat(float64(d)/float64(time.Millisecond), 'f', -1, 64))
	}
	return e
}

// Stringer adds v.String().
func (e *Event) Stringer(k string, v fmt.Stringer) *Event {
	if e != nil {
		if v == nil {
			e.key(k)
			e.buf.WriteString("null")
			return e
		}
		e.Str(k, v.String())
	}
	return e
}

// Interface adds v as JSON.
func (e *Event) Interface(k string, v any) *Event {
	if e != nil {
		b, err := json.Marshal(v)
		if err != nil {
			b = appendString(nil, err.Error())
		}
		e.key(k)
		e.buf.Write(b)
	}
	return e
}

// Array adds an array.
func (e *Event) Array(k string, a *Array) *Event {
	if e != nil {
		e.key(k)
		e.buf.WriteByte('[')
		for i, v := range a.items {
			if i > 0 {
				e.buf.WriteByte(',')
			}
			e.buf.Write(v)
		}
		e.buf.WriteByte(']')
	}
	return e
}

// Msgf writes the event with a formatted message.
func (e *Event) Msgf(format string, v ...any) {
	if e != nil {
		e.Msg(fmt.Sprintf(format, v...))
	}
}

// Msg writes the event.
func (e *Event) Msg(msg string) {
	if e == nil {
		return
	}
	if e.l.stamp {
		e.Str("time", time.Now().Format(time.RFC3339))
	}
	if e.l.caller {
		if _, file, line, ok := runtime.Caller(1); ok {
			e.Str("caller", file+":"+strconv.Itoa(line))
		}
	}
	if msg != "" {
		e.Str("message", msg)
	}
	e.buf.WriteString("}\n")
	e.l.w.mu.Lock()
	_, _ = e.l.w.w.Write(e.buf.Bytes())
	e.l.w.mu.Unlock()
	if e.level == FatalLevel {
		os.Exit(1)
	}
}

// Array is an array field.
type Array struct{ items [][]byte }

// Arr starts an array.
func Arr() *Array { return &Array{} }

// Str appends a string.
func (a *Array) Str(v string) *Array {
	a.items = append(a.items, appendString(nil, v))
	return a
}

func appendString(dst []byte, s string) []byte {
	b, _ := json.Marshal(s)
	return append(dst, b...)
}

// Print writes a debug event with fmt.Sprint(v...).
func (l *Logger) Print(v ...any) {
	if e := l.Debug(); e != nil {
		e.Msg(fmt.Sprint(v...))
	}
}
