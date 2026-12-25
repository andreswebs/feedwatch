package testsupport

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/andreswebs/feedwatch/core"
	"github.com/andreswebs/feedwatch/store"
)

// CheckRateLimitAndSourceContract asserts the store.Store rules for rate-limit
// bookkeeping, deferral, and feed source. Both the SQLite store and the
// in-memory double run it, so the two cannot drift apart unnoticed. newStore
// returns an empty, migrated store.
func CheckRateLimitAndSourceContract(t *testing.T, newStore func(*testing.T) store.Store) {
	t.Helper()
	const (
		url      = "https://blog.example/feed.xml"
		localURL = "urn:example:local"
	)
	ctx := context.Background()
	at := time.Date(2026, 7, 1, 8, 0, 0, 0, time.UTC)
	due := at.Add(time.Hour)

	add := func(t *testing.T, s store.Store, f core.Feed) core.Feed {
		t.Helper()
		got, err := s.AddFeed(ctx, f)
		if err != nil {
			t.Fatalf("AddFeed(%s): %v", f.URL, err)
		}
		return got
	}
	get := func(t *testing.T, s store.Store, ref string) core.Feed {
		t.Helper()
		got, err := s.GetFeed(ctx, ref)
		if err != nil {
			t.Fatalf("GetFeed(%s): %v", ref, err)
		}
		return got
	}
	rateLimit := func(t *testing.T, s store.Store) int {
		t.Helper()
		n, err := s.RecordRateLimited(ctx, url, "http 429", at, due)
		if err != nil {
			t.Fatalf("RecordRateLimited: %v", err)
		}
		return n
	}

	t.Run("rate limits count without penalizing", func(t *testing.T) {
		s := newStore(t)
		add(t, s, core.Feed{URL: url})
		if err := s.RecordFailure(ctx, url, core.CatHTTP, "http 500", at, at); err != nil {
			t.Fatal(err)
		}
		for want := 1; want <= 3; want++ {
			if got := rateLimit(t, s); got != want {
				t.Errorf("RecordRateLimited = %d, want %d", got, want)
			}
		}
		f := get(t, s, url)
		if f.RateLimitCount != 3 || f.FailureCount != 1 || f.Status != core.FeedActive {
			t.Errorf("rate limits = %d, failures = %d, status = %q; want 3, 1, active",
				f.RateLimitCount, f.FailureCount, f.Status)
		}
		if f.LastError != "http 429" || f.LastErrorAt == nil || !f.LastErrorAt.Equal(at) {
			t.Errorf("last error = %q at %v, want http 429 at %v", f.LastError, f.LastErrorAt, at)
		}
		if f.NextDueAt == nil || !f.NextDueAt.Equal(due) {
			t.Errorf("next due = %v, want %v", f.NextDueAt, due)
		}
	})

	t.Run("only a success ends a run of rate limits", func(t *testing.T) {
		s := newStore(t)
		add(t, s, core.Feed{URL: url})
		rateLimit(t, s)
		rateLimit(t, s)
		if err := s.RecordFailure(ctx, url, core.CatHTTP, "http 500", at, due); err != nil {
			t.Fatal(err)
		}
		if f := get(t, s, url); f.RateLimitCount != 2 || f.FailureCount != 1 {
			t.Errorf("after a failure: rate limits = %d, failures = %d; want 2, 1", f.RateLimitCount, f.FailureCount)
		}
		if _, err := s.RecordSuccess(ctx, url, at, due, ""); err != nil {
			t.Fatal(err)
		}
		if f := get(t, s, url); f.RateLimitCount != 0 {
			t.Errorf("after a success: rate limits = %d, want 0", f.RateLimitCount)
		}
	})

	t.Run("defer changes only the next due time", func(t *testing.T) {
		s := newStore(t)
		add(t, s, core.Feed{URL: url, Alias: "blog", Tags: []string{"ai"}, Interval: time.Hour})
		rateLimit(t, s)
		want := get(t, s, url)
		later := due.Add(time.Hour)
		if err := s.Defer(ctx, url, later); err != nil {
			t.Fatalf("Defer: %v", err)
		}
		want.NextDueAt = &later
		if got := get(t, s, url); !reflect.DeepEqual(got, want) {
			t.Errorf("after Defer:\n got %+v\nwant %+v", got, want)
		}
	})

	t.Run("unknown feed is a no-op, as for a failure", func(t *testing.T) {
		s := newStore(t)
		if err := s.RecordFailure(ctx, url, core.CatHTTP, "m", at, due); err != nil {
			t.Fatalf("RecordFailure: %v", err)
		}
		if n := rateLimit(t, s); n != 0 {
			t.Errorf("RecordRateLimited = %d, want 0", n)
		}
		if err := s.Defer(ctx, url, due); err != nil {
			t.Errorf("Defer: %v", err)
		}
	})

	t.Run("source is fixed at creation", func(t *testing.T) {
		s := newStore(t)
		if f := add(t, s, core.Feed{URL: url}); f.Source != core.SourceHTTP {
			t.Errorf("source of a feed added without one = %q, want http", f.Source)
		}
		if f := add(t, s, core.Feed{URL: localURL, Source: core.SourceLocal}); f.Source != core.SourceLocal {
			t.Errorf("source = %q, want local", f.Source)
		}
		add(t, s, core.Feed{URL: url, Source: core.SourceLocal})
		add(t, s, core.Feed{URL: localURL, Source: core.SourceHTTP})
		if f := get(t, s, url); f.Source != core.SourceHTTP {
			t.Errorf("source after a re-add = %q, want http", f.Source)
		}
		if f := get(t, s, localURL); f.Source != core.SourceLocal {
			t.Errorf("source after a re-add = %q, want local", f.Source)
		}
	})

	t.Run("selection by source", func(t *testing.T) {
		s := newStore(t)
		add(t, s, core.Feed{URL: url})
		add(t, s, core.Feed{URL: localURL, Source: core.SourceLocal})
		urls := func(feeds []core.Feed, err error) []string {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
			out := []string{}
			for _, f := range feeds {
				out = append(out, f.URL)
			}
			return out
		}
		cases := []struct {
			name string
			got  []string
			want []string
		}{
			{"due", urls(s.DueFeeds(ctx, at, core.ListFilter{})), []string{url}},
			{"due ignores the filter's source", urls(s.DueFeeds(ctx, at, core.ListFilter{Source: core.SourceLocal})), []string{url}},
			{"any", urls(s.ListFeeds(ctx, core.ListFilter{})), []string{url, localURL}},
			{"http", urls(s.ListFeeds(ctx, core.ListFilter{Source: core.SourceHTTP})), []string{url}},
			{"local", urls(s.ListFeeds(ctx, core.ListFilter{Source: core.SourceLocal})), []string{localURL}},
		}
		for _, tc := range cases {
			if !reflect.DeepEqual(tc.got, tc.want) {
				t.Errorf("%s = %v, want %v", tc.name, tc.got, tc.want)
			}
		}
	})
}
