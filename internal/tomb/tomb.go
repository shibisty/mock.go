// Package tomb is the part of gopkg.in/tomb.v1 that toxiproxy uses: a goroutine's
// lifecycle (Dying, Kill, Done, Wait).
package tomb

import (
	"errors"
	"fmt"
	"sync"
)

// ErrStillAlive is the reason of a tomb that is alive.
var ErrStillAlive = errors.New("tomb: still alive")

// Tomb tracks the lifecycle of a goroutine. The zero value is ready to use.
type Tomb struct {
	m      sync.Mutex
	dying  chan struct{}
	dead   chan struct{}
	reason error
}

func (t *Tomb) init() {
	t.m.Lock()
	if t.dead == nil {
		t.dead = make(chan struct{})
		t.dying = make(chan struct{})
		t.reason = ErrStillAlive
	}
	t.m.Unlock()
}

// Dead is closed when the goroutine has finished (Done).
func (t *Tomb) Dead() <-chan struct{} {
	t.init()
	return t.dead
}

// Dying is closed when the goroutine is asked to stop (Kill).
func (t *Tomb) Dying() <-chan struct{} {
	t.init()
	return t.dying
}

// Wait blocks until the goroutine has finished and returns the reason.
func (t *Tomb) Wait() error {
	t.init()
	<-t.dead
	t.m.Lock()
	defer t.m.Unlock()
	return t.reason
}

// Done marks the goroutine as finished. It must be called once, after Kill.
func (t *Tomb) Done() {
	t.Kill(nil)
	close(t.dead)
}

// Kill puts the tomb in a dying state with a reason (the first non-nil one wins).
func (t *Tomb) Kill(reason error) {
	t.init()
	t.m.Lock()
	defer t.m.Unlock()
	if reason == ErrStillAlive {
		panic("tomb: Kill with ErrStillAlive")
	}
	if t.reason == nil || t.reason == ErrStillAlive {
		t.reason = reason
	}
	select {
	case <-t.dying:
	default:
		close(t.dying)
	}
}

// Killf kills with a formatted error.
func (t *Tomb) Killf(f string, a ...any) error {
	err := fmt.Errorf(f, a...)
	t.Kill(err)
	return err
}

// Err is the reason, or ErrStillAlive.
func (t *Tomb) Err() error {
	t.init()
	t.m.Lock()
	defer t.m.Unlock()
	return t.reason
}
