// Package ratelimit limits mock APIs the way real ones do: a policy counts each client's
// requests (or tokens, or points), and the responses carry the provider's rate limit
// headers; past the limit the client gets the provider's error.
//
//	limit := ratelimit.NewWindow(5000, time.Hour) // GitHub: 5,000 requests an hour
//	mock.Get("/repos/:owner/:repo", ratelimit.Wrap(limit, getRepo, ratelimit.Options{
//		Headers:  []ratelimit.HeaderFunc{ratelimit.GitHub("core")},
//		Exceeded: githubRateLimited,
//	}))
//
// Two policies: Window, a fixed window that starts with the first request (GitHub's
// hourly limits), and Bucket, a token bucket that refills continuously (OpenAI's and
// Anthropic's per-minute limits), built on golang.org/x/time/rate (internal/rate).
package ratelimit

import (
	"math"
	"net"
	"net/http"
	"sync"
	"time"

	"mock"
	"mock/internal/rate"
)

// Result is the state of a client's limit after a request.
type Result struct {
	// Allowed is false when the request is over the limit (it is not counted then).
	Allowed bool
	// Limit is the quota of the window (or the bucket's size).
	Limit int
	// Remaining is what is left; Used = Limit - Remaining.
	Remaining, Used int
	// Cost is what the request counted (or would have).
	Cost int
	// Reset is when the whole quota is available again.
	Reset time.Time
	// Window is the policy's period.
	Window time.Duration
	// RetryAfter is how long to wait before the request can pass (0 when allowed).
	RetryAfter time.Duration
	// Now is the time of the request.
	Now time.Time
}

// Policy counts requests by key.
type Policy interface {
	// Take counts cost for key at now, unless that goes over the limit.
	Take(key string, cost int, now time.Time) Result
	// Exhaust uses up key's quota (to answer the next requests as limited).
	Exhaust(key string, now time.Time)
	// Reset forgets key.
	Reset(key string)
}

// Window is a fixed window: Limit per Period, counted from a client's first request; the
// quota comes back whole when the window ends.
type Window struct {
	Limit  int
	Period time.Duration
	mu     sync.Mutex
	state  map[string]*window
}

type window struct {
	start time.Time
	used  int
}

// NewWindow returns a fixed window policy.
func NewWindow(limit int, period time.Duration) *Window {
	return &Window{Limit: limit, Period: period}
}

func (w *Window) current(key string, now time.Time) *window {
	if w.state == nil {
		w.state = map[string]*window{}
	}
	s := w.state[key]
	if s == nil || !now.Before(s.start.Add(w.Period)) {
		s = &window{start: now}
		w.state[key] = s
	}
	return s
}

// Take implements Policy.
func (w *Window) Take(key string, cost int, now time.Time) Result {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := w.current(key, now)
	r := Result{Limit: w.Limit, Cost: cost, Reset: s.start.Add(w.Period), Window: w.Period, Now: now}
	if s.used+cost <= w.Limit {
		s.used += cost
		r.Allowed = true
	} else {
		r.RetryAfter = r.Reset.Sub(now)
	}
	r.Used = s.used
	r.Remaining = w.Limit - s.used
	return r
}

// Exhaust implements Policy.
func (w *Window) Exhaust(key string, now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.current(key, now).used = w.Limit
}

// Reset implements Policy.
func (w *Window) Reset(key string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.state, key)
}

// Bucket is a token bucket that holds Limit and refills at Limit per Period.
type Bucket struct {
	Limit  int
	Period time.Duration
	mu     sync.Mutex
	state  map[string]*rate.Limiter
}

// NewBucket returns a token bucket policy.
func NewBucket(limit int, period time.Duration) *Bucket {
	return &Bucket{Limit: limit, Period: period}
}

func (b *Bucket) every() rate.Limit {
	return rate.Limit(float64(b.Limit) / b.Period.Seconds())
}

func (b *Bucket) limiter(key string) *rate.Limiter {
	if b.state == nil {
		b.state = map[string]*rate.Limiter{}
	}
	l := b.state[key]
	if l == nil {
		l = rate.NewLimiter(b.every(), b.Limit)
		b.state[key] = l
	}
	return l
}

// after is how long the bucket takes to gain tokens.
func (b *Bucket) after(tokens float64) time.Duration {
	if tokens <= 0 {
		return 0
	}
	return time.Duration(math.Ceil(tokens / float64(b.every()) * float64(time.Second)))
}

// Take implements Policy.
func (b *Bucket) Take(key string, cost int, now time.Time) Result {
	b.mu.Lock()
	defer b.mu.Unlock()
	l := b.limiter(key)
	r := Result{Limit: b.Limit, Cost: cost, Window: b.Period, Now: now}
	tokens := l.TokensAt(now)
	if cost <= b.Limit && l.AllowN(now, cost) {
		r.Allowed = true
		tokens = l.TokensAt(now)
	} else if cost <= b.Limit {
		r.RetryAfter = b.after(float64(cost) - tokens)
	}
	r.Remaining = int(math.Floor(math.Max(tokens, 0)))
	r.Used = b.Limit - r.Remaining
	r.Reset = now.Add(b.after(float64(b.Limit) - tokens))
	return r
}

// Exhaust implements Policy.
func (b *Bucket) Exhaust(key string, now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	l := b.limiter(key)
	if t := l.TokensAt(now); t > 0 {
		l.AllowN(now, int(math.Ceil(t)))
	}
}

// Reset implements Policy.
func (b *Bucket) Reset(key string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.state, key)
}

// HeaderFunc writes rate limit headers for a result.
type HeaderFunc func(h http.Header, r Result)

// Options configure Wrap.
type Options struct {
	// Key identifies the client: by default the Authorization header, or else the
	// client's IP address.
	Key func(r *http.Request) string
	// Cost is what a request counts (default 1).
	Cost func(r *http.Request) int
	// Headers are written on every response (default IETF("default")).
	Headers []HeaderFunc
	// Exceeded answers a request over the limit (default: 429 Too Many Requests, text).
	Exceeded mock.Resolver
	// Now is the clock (default time.Now).
	Now func() time.Time
}

type resultKey struct{}

// FromContext returns the result of the request being answered (for Exceeded and the
// wrapped resolver).
func FromContext(c *mock.Context) (Result, bool) {
	r, ok := c.Request.Context().Value(resultKey{}).(Result)
	return r, ok
}

// DefaultKey is the Authorization header, or the client's IP address.
func DefaultKey(r *http.Request) string {
	if a := r.Header.Get("Authorization"); a != "" {
		return a
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// Wrap limits a resolver with a policy. When a request is over the limit, Exceeded answers
// it instead of next. Either way the headers are added to the response (unless next falls
// through with nil).
func Wrap(p Policy, next mock.Resolver, opts Options) mock.Resolver {
	if opts.Key == nil {
		opts.Key = DefaultKey
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Headers == nil {
		opts.Headers = []HeaderFunc{IETF("default")}
	}
	if opts.Exceeded == nil {
		opts.Exceeded = func(c *mock.Context) *mock.Response {
			return mock.Text("Too Many Requests", mock.Init{Status: http.StatusTooManyRequests})
		}
	}
	return func(c *mock.Context) *mock.Response {
		cost := 1
		if opts.Cost != nil {
			cost = opts.Cost(c.Request)
		}
		res := p.Take(opts.Key(c.Request), cost, opts.Now())
		ctx := *c
		ctx.Request = c.Request.WithContext(contextWith(c.Request, res))
		var resp *mock.Response
		if res.Allowed {
			resp = next(&ctx)
		} else {
			resp = opts.Exceeded(&ctx)
		}
		if resp != nil {
			if resp.Header == nil {
				resp.Header = http.Header{}
			}
			for _, h := range opts.Headers {
				h(resp.Header, res)
			}
		}
		return resp
	}
}
