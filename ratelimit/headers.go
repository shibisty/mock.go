package ratelimit

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"time"
)

func contextWith(r *http.Request, res Result) context.Context {
	return context.WithValue(r.Context(), resultKey{}, res)
}

func seconds(d time.Duration) int64 {
	if d <= 0 {
		return 0
	}
	return int64(math.Ceil(d.Seconds()))
}

// RetryAfter writes Retry-After (whole seconds, rounded up) on limited responses.
func RetryAfter(h http.Header, r Result) {
	if !r.Allowed {
		h.Set("Retry-After", strconv.FormatInt(seconds(r.RetryAfter), 10))
	}
}

// IETF writes the RateLimit-Policy and RateLimit fields of the IETF draft
// (draft-ietf-httpapi-ratelimit-headers-12): RateLimit-Policy: "name";q=100;w=60 and
// RateLimit: "name";a=50;w=30 (available quota; seconds until the quota is back).
func IETF(policy string) HeaderFunc {
	name := strconv.Quote(policy)
	return func(h http.Header, r Result) {
		h.Set("RateLimit-Policy", fmt.Sprintf("%s;q=%d;w=%d", name, r.Limit, seconds(r.Window)))
		h.Set("RateLimit", fmt.Sprintf("%s;a=%d;w=%d", name, r.Remaining, seconds(r.Reset.Sub(r.Now))))
	}
}

// GitHub writes GitHub's x-ratelimit-limit, -remaining, -used, -reset (UTC epoch seconds)
// and -resource ("core", "search", "graphql" ...).
func GitHub(resource string) HeaderFunc {
	return func(h http.Header, r Result) {
		h.Set("X-Ratelimit-Limit", strconv.Itoa(r.Limit))
		h.Set("X-Ratelimit-Remaining", strconv.Itoa(r.Remaining))
		h.Set("X-Ratelimit-Reset", strconv.FormatInt(r.Reset.Unix(), 10))
		h.Set("X-Ratelimit-Used", strconv.Itoa(r.Used))
		h.Set("X-Ratelimit-Resource", resource)
	}
}

// OpenAI writes OpenAI's x-ratelimit-limit-<kind>, x-ratelimit-remaining-<kind> and
// x-ratelimit-reset-<kind> (time until the limit is back, as "1s", "6m0s", "20ms"); kind
// is "requests", "tokens" or "project-tokens".
func OpenAI(kind string) HeaderFunc {
	return func(h http.Header, r Result) {
		h.Set("X-Ratelimit-Limit-"+kind, strconv.Itoa(r.Limit))
		h.Set("X-Ratelimit-Remaining-"+kind, strconv.Itoa(r.Remaining))
		h.Set("X-Ratelimit-Reset-"+kind, r.Reset.Sub(r.Now).Round(time.Millisecond).String())
	}
}

// Anthropic writes Anthropic's anthropic-ratelimit-<kind>-limit, -remaining and -reset
// (RFC 3339, when the limit is fully back); kind is "requests", "tokens", "input-tokens"
// or "output-tokens". Token counts left are rounded to the nearest thousand, as Anthropic
// does.
func Anthropic(kind string) HeaderFunc {
	return func(h http.Header, r Result) {
		remaining := r.Remaining
		if kind != "requests" {
			remaining = int(math.Round(float64(remaining)/1000)) * 1000
		}
		h.Set("Anthropic-Ratelimit-"+kind+"-Limit", strconv.Itoa(r.Limit))
		h.Set("Anthropic-Ratelimit-"+kind+"-Remaining", strconv.Itoa(remaining))
		h.Set("Anthropic-Ratelimit-"+kind+"-Reset", r.Reset.UTC().Format(time.RFC3339))
	}
}
