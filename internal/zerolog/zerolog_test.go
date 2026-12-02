package zerolog

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestLogger(t *testing.T) {
	var b bytes.Buffer
	l := New(&b).With().Str("name", "p").Int("n", 1).Logger()
	l.Info().Str("s", "a\"b").Int("i", 2).Int64("j", 3).Float32("f", 1.5).Bool("ok", true).
		Err(errors.New("e")).Dur("d", 1500*time.Microsecond).Stringer("u", &url.URL{Path: "/x"}).Stringer("nil", nil).
		Interface("v", map[string]int{"a": 1}).Interface("bad", func() {}).Array("arr", Arr().Str("x").Str("y")).Msg("hello")
	want := `{"level":"info","name":"p","n":1,"s":"a\"b","i":2,"j":3,"f":1.5,"ok":true,"error":"e","d":1.5,"u":"/x","nil":null,"v":{"a":1},"bad":"json: unsupported type: func()","arr":["x","y"],"message":"hello"}` + "\n"
	if b.String() != want {
		t.Errorf("%s", b.String())
	}
	b.Reset()
	l.Trace().Msg("hidden")
	tl := l.Level(TraceLevel)
	tl.Trace().Msgf("%d", 7)
	l.Warn().Msg("")
	l.Err(nil).Msg("nil error")
	l.Err(errors.New("x")).Msg("")
	el := l.Level(ErrorLevel)
	el.Warn().Msg("hidden")
	l.Print("p", 1)
	if b.String() != `{"level":"trace","name":"p","n":1,"message":"7"}`+"\n"+`{"level":"warn","name":"p","n":1}`+"\n"+
		`{"level":"info","name":"p","n":1,"message":"nil error"}`+"\n"+`{"level":"error","name":"p","n":1,"error":"x"}`+"\n"+
		`{"level":"debug","name":"p","n":1,"message":"p1"}`+"\n" {
		t.Errorf("%s", b.String())
	}
	b.Reset()
	cl := New(&b).With().Caller().Timestamp().Logger()
	cl.Debug().Msg("c")
	if !strings.Contains(b.String(), `"time":"`) || !strings.Contains(b.String(), `zerolog_test.go:`) {
		t.Error(b.String())
	}
	nop := Nop()
	nop.Info().Str("a", "b").Msg("nothing")
	dl := New(nil)
	dl.Info().Msg("discarded")
	ctx := l.WithContext(context.Background())
	if Ctx(ctx).Debug() == nil || Ctx(context.Background()).Error() != nil {
		t.Error("Ctx")
	}
	for _, s := range []string{"trace", "debug", "info", "warn", "error", "fatal", "panic", "disabled", ""} {
		if lvl, err := ParseLevel(s); err != nil || lvl.String() != s && s != "" {
			t.Error(s, lvl, err)
		}
	}
	if _, err := ParseLevel("loud"); err == nil || Level(42).String() != "" {
		t.Error("loud")
	}
	var nilLogger *Logger
	if nilLogger.Info() != nil {
		t.Error("nil logger")
	}
}
