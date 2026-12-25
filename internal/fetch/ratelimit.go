package fetch

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/andreswebs/feedwatch/core"
)

// maxPlausibleWait separates the two meanings a reset header can have: a value
// of at most this many seconds is a wait, and a larger one is a Unix timestamp.
const maxPlausibleWait = 366 * 24 * time.Hour

// readRateLimit reports what a response's headers say about the caller's request
// budget at the time now. The first header holding a valid wait wins; one that is
// malformed, zero, negative, or in the past is passed over.
func readRateLimit(h http.Header, now time.Time) core.RateLimit {
	wait := retryAfterWait(h.Get("Retry-After"), now)
	if wait == 0 {
		wait = resetWait(h.Get("RateLimit-Reset"), now)
	}
	if wait == 0 {
		wait = resetWait(h.Get("X-RateLimit-Reset"), now)
	}
	return core.RateLimit{
		Wait:      wait,
		Exhausted: isZero(h.Get("RateLimit-Remaining")) || isZero(h.Get("X-RateLimit-Remaining")),
	}
}

// retryDecision decides whether to retry a transient failure within the fetch,
// and after how long. A 429 naming a wait is retried after exactly that wait, or
// not at all when the wait outlasts the remaining timeout: sleeping into the
// deadline would spend the time and still fail.
func retryDecision(status int, wait, backoff, remaining time.Duration) (delay time.Duration, retry bool) {
	if status != http.StatusTooManyRequests || wait <= 0 {
		return backoff, true
	}
	if wait > remaining {
		return 0, false
	}
	return wait, true
}

func retryAfterWait(value string, now time.Time) time.Duration {
	if n, ok := positiveInt(value); ok {
		return seconds(n)
	}
	if t, err := http.ParseTime(strings.TrimSpace(value)); err == nil {
		return max(0, t.Sub(now))
	}
	return 0
}

func resetWait(value string, now time.Time) time.Duration {
	n, ok := positiveInt(value)
	if !ok {
		return 0
	}
	wait := seconds(n)
	if wait <= maxPlausibleWait || wait == math.MaxInt64 {
		return wait
	}
	return max(0, time.Unix(n, 0).Sub(now))
}

func positiveInt(value string) (int64, bool) {
	n, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	return n, err == nil && n > 0
}

// seconds converts a count of seconds, saturating instead of overflowing so that
// an absurd header value is a very long wait and never a negative one.
func seconds(n int64) time.Duration {
	if n > math.MaxInt64/int64(time.Second) {
		return math.MaxInt64
	}
	return time.Duration(n) * time.Second
}

// isZero reports whether a remaining-requests header declares none left. Servers
// send both "0" and "0.0".
func isZero(value string) bool {
	n, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	return err == nil && n == 0
}
