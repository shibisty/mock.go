package data

// The hooks emitter: a port of the parts of rettime's Emitter that collections use.

// Event is the base of hook events.
type Event struct {
	defaultPrevented bool
	stopped          bool
}

// PreventDefault cancels the operation the event announces (where it can be canceled).
func (e *Event) PreventDefault() { e.defaultPrevented = true }

// DefaultPrevented reports whether PreventDefault was called.
func (e *Event) DefaultPrevented() bool { return e.defaultPrevented }

// StopImmediatePropagation keeps the remaining listeners from being called.
func (e *Event) StopImmediatePropagation() { e.stopped = true }

func (e *Event) base() *Event { return e }

// CreateEvent is emitted before a created record is added to its collection.
type CreateEvent struct {
	Event
	Record        *Record
	InitialValues any
	// Restored is true when an existing record is restored (e.g. hydrated from storage)
	// instead of created anew.
	Restored bool
}

// UpdateEvent is emitted for every change of a record update. Preventing it reverts the
// change.
type UpdateEvent struct {
	Event
	PrevRecord *Record
	NextRecord *Record
	Path       []any
	PrevValue  any
	NextValue  any
}

// DeleteEvent is emitted before a record is deleted. Preventing it keeps the record.
type DeleteEvent struct {
	Event
	DeletedRecord *Record
}

type baseEvent interface{ base() *Event }

// ListenerOption configures a listener.
type ListenerOption func(*listenerOptions)

type listenerOptions struct {
	once   bool
	signal *abortSignal
}

// Once removes the listener after its first call.
func Once() ListenerOption { return func(o *listenerOptions) { o.once = true } }

func withSignal(s *abortSignal) ListenerOption {
	return func(o *listenerOptions) { o.signal = s }
}

type listener[E baseEvent] struct {
	fn      func(E)
	once    bool
	removed bool
}

type emitter[E baseEvent] struct {
	list []*listener[E]
}

func (em *emitter[E]) add(fn func(E), prepend bool, opts []ListenerOption) func() {
	var o listenerOptions
	for _, opt := range opts {
		opt(&o)
	}
	if o.signal != nil && o.signal.aborted {
		return func() {}
	}
	l := &listener[E]{fn: fn, once: o.once}
	if prepend {
		em.list = append([]*listener[E]{l}, em.list...)
	} else {
		em.list = append(em.list, l)
	}
	remove := func() { em.remove(l) }
	if o.signal != nil {
		o.signal.onAbort(remove)
	}
	return remove
}

func (em *emitter[E]) remove(l *listener[E]) {
	for i, x := range em.list {
		if x == l {
			l.removed = true
			em.list = append(em.list[:i:i], em.list[i+1:]...)
			return
		}
	}
}

func (em *emitter[E]) count() int { return len(em.list) }

// emit calls the listeners registered when it starts, in order, until one stops the
// propagation.
func (em *emitter[E]) emit(e E) {
	snapshot := append([]*listener[E](nil), em.list...)
	for _, l := range snapshot {
		if e.base().stopped {
			break
		}
		l.fn(e)
		if l.once {
			em.remove(l)
		}
	}
}

// Hooks are a collection's life-cycle events.
type Hooks struct {
	create emitter[*CreateEvent]
	update emitter[*UpdateEvent]
	delete emitter[*DeleteEvent]
}

// OnCreate adds a create listener; the returned function removes it.
func (h *Hooks) OnCreate(fn func(*CreateEvent), opts ...ListenerOption) func() {
	return h.create.add(fn, false, opts)
}

// EarlyOnCreate adds a create listener before the others.
func (h *Hooks) EarlyOnCreate(fn func(*CreateEvent), opts ...ListenerOption) func() {
	return h.create.add(fn, true, opts)
}

// OnUpdate adds an update listener.
func (h *Hooks) OnUpdate(fn func(*UpdateEvent), opts ...ListenerOption) func() {
	return h.update.add(fn, false, opts)
}

// EarlyOnUpdate adds an update listener before the others.
func (h *Hooks) EarlyOnUpdate(fn func(*UpdateEvent), opts ...ListenerOption) func() {
	return h.update.add(fn, true, opts)
}

// OnDelete adds a delete listener.
func (h *Hooks) OnDelete(fn func(*DeleteEvent), opts ...ListenerOption) func() {
	return h.delete.add(fn, false, opts)
}

// EarlyOnDelete adds a delete listener before the others.
func (h *Hooks) EarlyOnDelete(fn func(*DeleteEvent), opts ...ListenerOption) func() {
	return h.delete.add(fn, true, opts)
}

// ListenerCount is the number of listeners of an event ("create", "update", "delete"),
// or of all events for "".
func (h *Hooks) ListenerCount(event string) int {
	switch event {
	case "create":
		return h.create.count()
	case "update":
		return h.update.count()
	case "delete":
		return h.delete.count()
	case "":
		return h.create.count() + h.update.count() + h.delete.count()
	}
	return 0
}

// abortSignal is an AbortController's signal.
type abortSignal struct {
	aborted   bool
	callbacks []func()
}

func (s *abortSignal) onAbort(fn func()) { s.callbacks = append(s.callbacks, fn) }

func (s *abortSignal) abort() {
	if s.aborted {
		return
	}
	s.aborted = true
	for _, fn := range s.callbacks {
		fn()
	}
	s.callbacks = nil
}
