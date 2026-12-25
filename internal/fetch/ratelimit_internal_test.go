package fetch

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/quick"
	"time"

	"github.com/andreswebs/feedwatch/core"
)

var (
	quickConfig = &quick.Config{MaxCount: 200}
	testNow     = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
)

func randCase(r *rand.Rand, s string) string {
	b := []byte(s)
	for i := range b {
		if r.Intn(2) == 0 {
			b[i] = strings.ToUpper(string(b[i]))[0]
		} else {
			b[i] = strings.ToLower(string(b[i]))[0]
		}
	}
	return string(b)
}

func randInvalidWait(r *rand.Rand) string {
	options := []string{
		"", " ", "0", "-0", "soon", "1.5", "0x10", "1e3", "60s",
		strconv.Itoa(-1 - r.Intn(1_000_000)),
		testNow.Add(-time.Duration(r.Intn(1_000_000)) * time.Second).Format(http.TimeFormat),
		"99999999999999999999999",
	}
	return options[r.Intn(len(options))]
}

// headerCase is a random subset of the three wait headers, with valid and invalid
// values, and the wait of the first valid one in precedence order.
type headerCase struct {
	Header http.Header
	Want   time.Duration
}

func (headerCase) Generate(r *rand.Rand, _ int) reflect.Value {
	c := headerCase{Header: http.Header{}}
	for _, name := range []string{"Retry-After", "RateLimit-Reset", "X-RateLimit-Reset"} {
		switch r.Intn(3) {
		case 0:
			c.Header.Set(randCase(r, name), randInvalidWait(r))
		case 1:
			n := 1 + r.Intn(100_000)
			c.Header.Set(randCase(r, name), strconv.Itoa(n))
			if c.Want == 0 {
				c.Want = time.Duration(n) * time.Second
			}
		}
	}
	return reflect.ValueOf(c)
}

// **Feature: 004-improvements, Property 1: For all header sets and times now,
// readRateLimit returns the wait of the first header, in the order Retry-After,
// RateLimit-Reset, X-RateLimit-Reset, whose value is valid, whatever the letter
// case of the header names.**
func TestPropertyRateLimitHeaderPrecedence(t *testing.T) {
	if err := quick.Check(func(c headerCase) bool {
		return readRateLimit(c.Header, testNow).Wait == c.Want
	}, quickConfig); err != nil {
		t.Error(err)
	}
}

// **Feature: 004-improvements, Property 2: For all positive integers n up to
// maxPlausibleWait in seconds, a reset header of n yields a wait of n seconds; for
// all timestamps t later than now and beyond that bound, a reset header of t
// yields t - now; and for all future HTTP dates d, Retry-After: d yields
// d - now.**
func TestPropertyResetValueInterpretation(t *testing.T) {
	const bound = int64(maxPlausibleWait / time.Second)
	read := func(name, value string) time.Duration {
		h := http.Header{}
		h.Set(name, value)
		return readRateLimit(h, testNow).Wait
	}
	if err := quick.Check(func(a, b uint32) bool {
		n := 1 + int64(a)%bound
		ahead := time.Duration(1+b%100_000_000) * time.Second
		at := testNow.Add(ahead)
		for _, name := range []string{"RateLimit-Reset", "X-RateLimit-Reset"} {
			if read(name, strconv.FormatInt(n, 10)) != time.Duration(n)*time.Second {
				return false
			}
			if read(name, strconv.FormatInt(at.Unix(), 10)) != ahead {
				return false
			}
		}
		return read("Retry-After", at.Format(http.TimeFormat)) == ahead
	}, quickConfig); err != nil {
		t.Error(err)
	}
	if got := read("X-RateLimit-Reset", strconv.FormatInt(bound, 10)); got != maxPlausibleWait {
		t.Errorf("reset at the bound = %s, want %s", got, maxPlausibleWait)
	}
}

// **Feature: 004-improvements, Property 3: For all header values that are not a
// positive integer and not a future HTTP date, and for all timestamps at or before
// now, readRateLimit returns a zero wait when no other valid header is
// present.**
func TestPropertyInvalidValuesCarryNoHint(t *testing.T) {
	if err := quick.Check(func(seed int64, pick uint8, past uint32) bool {
		r := rand.New(rand.NewSource(seed)) //nolint:gosec // G404: test data, not a secret
		names := []string{"Retry-After", "RateLimit-Reset", "X-RateLimit-Reset"}
		h := http.Header{}
		h.Set(names[int(pick)%len(names)], randInvalidWait(r))
		stamp := http.Header{}
		stamp.Set(names[1+int(pick)%2], strconv.FormatInt(testNow.Unix()-int64(past%1_000_000_000), 10))
		return readRateLimit(h, testNow).Wait == 0 && readRateLimit(stamp, testNow).Wait == 0
	}, quickConfig); err != nil {
		t.Error(err)
	}
}

func TestReadRateLimitAbsurdValueStaysPositive(t *testing.T) {
	for _, name := range []string{"Retry-After", "X-RateLimit-Reset"} {
		h := http.Header{}
		h.Set(name, strconv.FormatInt(math.MaxInt64, 10))
		if got := readRateLimit(h, testNow).Wait; got <= maxPlausibleWait {
			t.Errorf("%s of MaxInt64 = %s, want a very long wait", name, got)
		}
	}
}

func TestReadRateLimitExhausted(t *testing.T) {
	cases := map[string]bool{"": false, "0": true, "0.0": true, " 0 ": true, "1": false, "0.5": false, "none": false}
	for _, name := range []string{"RateLimit-Remaining", "X-RateLimit-Remaining"} {
		for value, want := range cases {
			h := http.Header{}
			h.Set(name, value)
			if got := readRateLimit(h, testNow).Exhausted; got != want {
				t.Errorf("%s: %q exhausted = %v, want %v", name, value, got, want)
			}
		}
	}
}

// **Feature: 004-improvements, Property 4: For all waits w, backoffs b, and
// remaining timeouts r, retryDecision(429, w, b, r) retries after exactly w when
// 0 < w <= r, does not retry when w > r, and retries after b when w == 0; it never
// returns a delay greater than r together with retry == true when a hint is
// present.**
func TestPropertyRetryDecisionRespectsTheTimeout(t *testing.T) {
	if err := quick.Check(func(wait, backoff, remaining uint16) bool {
		w, b, r := time.Duration(wait), time.Duration(backoff)+1, time.Duration(remaining)
		if d, retry := retryDecision(http.StatusTooManyRequests, 0, b, r); !retry || d != b {
			return false
		}
		if d, retry := retryDecision(http.StatusServiceUnavailable, w, b, r); !retry || d != b {
			return false
		}
		if w == 0 {
			return true
		}
		if d, retry := retryDecision(http.StatusTooManyRequests, w, b, w); !retry || d != w {
			return false
		}
		d, retry := retryDecision(http.StatusTooManyRequests, w, b, r)
		return retry == (w <= r) && (!retry || d == w)
	}, quickConfig); err != nil {
		t.Error(err)
	}
}

// scripted serves one canned response per request, repeating the last, and
// returns a client whose sleeps are recorded instead of slept.
type response struct {
	status int
	header map[string]string
}

func scripted(t *testing.T, script []response, opts ...Option) (c *Client, url string, calls *atomic.Int32, slept *[]time.Duration) {
	t.Helper()
	calls, slept = &atomic.Int32{}, &[]time.Duration{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		r := script[min(int(calls.Add(1)), len(script))-1]
		for k, v := range r.header {
			w.Header().Set(k, v)
		}
		w.WriteHeader(r.status)
	}))
	t.Cleanup(srv.Close)
	c, err := New(opts...)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	c.sleep = func(_ context.Context, d time.Duration) error {
		*slept = append(*slept, d)
		return nil
	}
	return c, srv.URL, calls, slept
}

func TestFetchWaitsOutARateLimitThatFits(t *testing.T) {
	c, url, calls, slept := scripted(t, []response{
		{429, map[string]string{"X-RateLimit-Reset": "1"}},
		{200, nil},
	}, WithRetry(3, time.Minute))
	if _, err := c.Fetch(context.Background(), core.FetchRequest{URL: url}); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if calls.Load() != 2 || !slices.Equal(*slept, []time.Duration{time.Second}) {
		t.Errorf("requests = %d, sleeps = %v; want 2, [1s]", calls.Load(), *slept)
	}
}

func TestFetchStopsWhenTheRateLimitOutlastsTheTimeout(t *testing.T) {
	c, url, calls, slept := scripted(t,
		[]response{{429, map[string]string{"Retry-After": "60"}}},
		WithRetry(3, time.Millisecond), WithTimeout(30*time.Second))
	_, err := c.Fetch(context.Background(), core.FetchRequest{URL: url})
	var fe *core.FeedError
	if !errors.As(err, &fe) {
		t.Fatalf("error = %v, want a FeedError", err)
	}
	if fe.Category != core.CatHTTP || fe.Status != 429 || fe.RetryAfter != time.Minute || fe.Remedy == "" {
		t.Errorf("error = %+v, want an http 429 with a 60s RetryAfter and a remedy", fe)
	}
	if calls.Load() != 1 || len(*slept) != 0 {
		t.Errorf("requests = %d, sleeps = %v; want 1 and none", calls.Load(), *slept)
	}
}

// TestFetchForbidden covers the 403 that means a spent budget, which needs both
// signals, beside every 403 that means a refusal. None is ever retried, not even
// when the wait fits the timeout.
func TestFetchForbidden(t *testing.T) {
	for name, tt := range map[string]struct {
		header map[string]string
		wait   time.Duration
		remedy string
	}{
		"no requests left and a wait": {map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "1"}, time.Second, "--per-host-delay"},
		"no requests left, no wait":   {map[string]string{"X-RateLimit-Remaining": "0"}, 0, "--user-agent"},
		"a wait alone":                {map[string]string{"Retry-After": "1"}, 0, "--user-agent"},
		"requests left and a wait":    {map[string]string{"X-RateLimit-Remaining": "5", "X-RateLimit-Reset": "1"}, 0, "--user-agent"},
		"no rate-limit headers":       {nil, 0, "--user-agent"},
	} {
		t.Run(name, func(t *testing.T) {
			c, url, calls, slept := scripted(t, []response{{403, tt.header}}, WithRetry(3, time.Millisecond))
			_, err := c.Fetch(context.Background(), core.FetchRequest{URL: url})
			var fe *core.FeedError
			if !errors.As(err, &fe) || fe.Status != 403 || fe.RetryAfter != tt.wait || !strings.Contains(fe.Remedy, tt.remedy) {
				t.Errorf("error = %+v, want a 403 with RetryAfter %s and a remedy naming %s", fe, tt.wait, tt.remedy)
			}
			if calls.Load() != 1 || len(*slept) != 0 {
				t.Errorf("requests = %d, sleeps = %v; want 1 and none", calls.Load(), *slept)
			}
		})
	}
}

func TestFetchRateLimitWithoutAHintUsesTheBackoff(t *testing.T) {
	c, url, calls, slept := scripted(t, []response{{429, nil}}, WithRetry(2, 7*time.Millisecond))
	_, err := c.Fetch(context.Background(), core.FetchRequest{URL: url})
	var fe *core.FeedError
	if !errors.As(err, &fe) || fe.Status != 429 || fe.RetryAfter != 0 {
		t.Fatalf("error = %+v, want a 429 with no RetryAfter", err)
	}
	if calls.Load() != 2 || !slices.Equal(*slept, []time.Duration{7 * time.Millisecond}) {
		t.Errorf("requests = %d, sleeps = %v; want 2, [7ms]", calls.Load(), *slept)
	}
}

func TestFetchReportsTheHintOfTheFinalResponse(t *testing.T) {
	c, url, _, _ := scripted(t, []response{
		{429, map[string]string{"Retry-After": "1"}},
		{429, nil},
	}, WithRetry(2, time.Millisecond))
	_, err := c.Fetch(context.Background(), core.FetchRequest{URL: url})
	var fe *core.FeedError
	if !errors.As(err, &fe) || fe.RetryAfter != 0 {
		t.Errorf("error = %+v, want no RetryAfter: the first hint was already waited out", err)
	}
}

func TestFetchReportsRateLimitOnSuccess(t *testing.T) {
	want := core.RateLimit{Wait: 45 * time.Second, Exhausted: true}
	for _, status := range []int{http.StatusOK, http.StatusNotModified} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			c, url, _, _ := scripted(t, []response{{status, map[string]string{
				"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "45",
			}}})
			res, err := c.Fetch(context.Background(), core.FetchRequest{URL: url})
			if err != nil {
				t.Fatalf("Fetch: %v", err)
			}
			if res.RateLimit != want {
				t.Errorf("RateLimit = %+v, want %+v", res.RateLimit, want)
			}
		})
	}
}

func TestFetchSingleAttemptNeverRetries(t *testing.T) {
	for _, status := range []int{429, 503} {
		c, url, calls, slept := scripted(t, []response{{status, nil}}, WithRetry(1, time.Millisecond))
		if _, err := c.Fetch(context.Background(), core.FetchRequest{URL: url}); err == nil {
			t.Fatalf("%d: want an error", status)
		}
		if calls.Load() != 1 || len(*slept) != 0 {
			t.Errorf("%d: requests = %d, sleeps = %v; want 1 and none", status, calls.Load(), *slept)
		}
	}
}

func TestFetchErrorsCarryARemedyOnlyWhenOneExists(t *testing.T) {
	for status, want := range map[int]bool{401: true, 403: true, 429: true, 404: false, 503: false} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			c, url, _, _ := scripted(t, []response{{status, nil}})
			_, err := c.Fetch(context.Background(), core.FetchRequest{URL: url})
			var fe *core.FeedError
			if !errors.As(err, &fe) {
				t.Fatalf("error = %v, want a FeedError", err)
			}
			if got := fe.Remedy != ""; got != want {
				t.Errorf("remedy = %q, want one: %v", fe.Remedy, want)
			}
		})
	}
}
