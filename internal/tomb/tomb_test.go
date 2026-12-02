package tomb

import (
	"errors"
	"testing"
)

func TestTomb(t *testing.T) {
	var tb Tomb
	if tb.Err() != ErrStillAlive {
		t.Error(tb.Err())
	}
	select {
	case <-tb.Dying():
		t.Fatal("dying")
	default:
	}
	go func() {
		<-tb.Dying()
		tb.Done()
	}()
	err := tb.Killf("stop %d", 1)
	if err.Error() != "stop 1" {
		t.Error(err)
	}
	tb.Kill(errors.New("second"))
	if got := tb.Wait(); got == nil || got.Error() != "stop 1" {
		t.Error(got)
	}
	<-tb.Dead()
	var clean Tomb
	clean.Done()
	if clean.Wait() != nil {
		t.Error("nil reason")
	}
	defer func() {
		if recover() == nil {
			t.Error("no panic")
		}
	}()
	var p Tomb
	p.Kill(ErrStillAlive)
}
