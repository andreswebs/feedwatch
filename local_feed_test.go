package feedwatch_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/andreswebs/feedwatch"
	"github.com/andreswebs/feedwatch/core"
	"github.com/andreswebs/feedwatch/internal/testsupport"
)

const (
	fetchedURL = "https://a.example/feed"
	localURL   = "https://b.example/source"
	localURN   = "urn:example:notes"
)

// newLocalFeedApp seeds one fetched feed and two local ones, all in lane x, and
// collects the advisory codes raised.
func newLocalFeedApp(t *testing.T) (app *feedwatch.App, st *testsupport.InMemoryStore, requested func() []string, warned *[]string) {
	t.Helper()
	warned = &[]string{}
	app, st, fetcher := newPollApp(t, noDelay, func(code, _, _ string, _ any) { *warned = append(*warned, code) },
		pollFeed{url: fetchedURL, tags: []string{"x"}})
	for alias, url := range map[string]string{"local": localURL, "notes": localURN} {
		f := core.Feed{URL: url, Alias: alias, Tags: []string{"x"}, Status: core.FeedActive, Source: core.SourceLocal}
		if _, err := st.AddFeed(context.Background(), f); err != nil {
			t.Fatal(err)
		}
	}
	requested = func() []string {
		var out []string
		for _, u := range []string{fetchedURL, localURL, localURN} {
			for range fetcher.Requests(u) {
				out = append(out, u)
			}
		}
		return out
	}
	return app, st, requested, warned
}

// TestUnnamedSelectionsIgnoreLocalFeeds covers every way to select feeds without
// naming them, for both commands that fetch.
func TestUnnamedSelectionsIgnoreLocalFeeds(t *testing.T) {
	ctx := context.Background()
	poll := func(req feedwatch.PollRequest) func(*feedwatch.App) (int, int, error) {
		return func(a *feedwatch.App) (int, int, error) {
			res, err := a.Poll(ctx, req)
			return res.Polled, res.Skipped + res.Deferred, err
		}
	}
	check := func(req feedwatch.CheckRequest) func(*feedwatch.App) (int, int, error) {
		return func(a *feedwatch.App) (int, int, error) {
			res, err := a.Check(ctx, req)
			return res.Checked, res.Deferred, err
		}
	}
	for name, run := range map[string]func(*feedwatch.App) (int, int, error){
		"poll due":          poll(feedwatch.PollRequest{}),
		"poll force":        poll(feedwatch.PollRequest{Force: true}),
		"poll tag":          poll(feedwatch.PollRequest{Tags: []string{"x"}}),
		"poll tag by force": poll(feedwatch.PollRequest{Tags: []string{"x"}, Force: true}),
		"check":             check(feedwatch.CheckRequest{}),
		"check tag":         check(feedwatch.CheckRequest{Tags: []string{"x"}}),
	} {
		t.Run(name, func(t *testing.T) {
			app, _, requested, warned := newLocalFeedApp(t)
			visited, others, err := run(app)
			if err != nil || visited != 1 || others != 0 {
				t.Errorf("visited = %d, skipped or deferred = %d, err = %v, want 1, 0, nil", visited, others, err)
			}
			if got := requested(); !reflect.DeepEqual(got, []string{fetchedURL}) {
				t.Errorf("requested %v, want only the fetched feed", got)
			}
			if len(*warned) != 0 {
				t.Errorf("warnings = %v, want none", *warned)
			}
		})
	}
}

func TestNamingALocalFeedIsAUsageError(t *testing.T) {
	ctx := context.Background()
	commands := map[string]func(*feedwatch.App, []string) error{
		"poll": func(a *feedwatch.App, refs []string) error {
			_, err := a.Poll(ctx, feedwatch.PollRequest{Feeds: refs})
			return err
		},
		"check": func(a *feedwatch.App, refs []string) error {
			_, err := a.Check(ctx, feedwatch.CheckRequest{Feeds: refs})
			return err
		},
	}
	for name, tt := range map[string]struct {
		refs   []string
		want   []string
		remedy string
	}{
		"alone":             {[]string{"local"}, []string{localURL}, "feedwatch ingest"},
		"beside a fetched":  {[]string{fetchedURL, "local", localURN}, []string{localURL, localURN}, "feedwatch ingest"},
		"after an unknown":  {[]string{"nope", "local"}, []string{"nope"}, ""},
		"before an unknown": {[]string{"local", "nope"}, []string{"nope"}, ""},
	} {
		for command, run := range commands {
			t.Run(command+" "+name, func(t *testing.T) {
				app, _, requested, _ := newLocalFeedApp(t)
				err := run(app, tt.refs)
				fe, ok := errors.AsType[*core.FeedError](err)
				if !ok || fe.Category != core.CatUsage {
					t.Fatalf("err = %v, want a usage error", err)
				}
				for _, w := range tt.want {
					if !strings.Contains(err.Error(), w) {
						t.Errorf("error %q does not name %q", err, w)
					}
				}
				if !strings.Contains(fe.Hint(), tt.remedy) {
					t.Errorf("hint = %q, want it to name %q", fe.Hint(), tt.remedy)
				}
				if got := requested(); len(got) != 0 {
					t.Errorf("requested %v, want nothing", got)
				}
			})
		}
	}
}

func TestAddOfALocalFeedChangesNothing(t *testing.T) {
	ctx := context.Background()
	app, st, requested, warned := newLocalFeedApp(t)
	before, err := st.GetFeed(ctx, localURL)
	if err != nil {
		t.Fatal(err)
	}

	res, err := app.Add(ctx, feedwatch.AddRequest{URL: localURL, Alias: "other", Tags: []string{"y"}})
	if err != nil {
		t.Fatalf("Add = %v, want nil", err)
	}
	if res.Created || res.URL != localURL || res.Alias != "local" || !reflect.DeepEqual(res.Tags, []string{"x"}) {
		t.Errorf("result = %+v, want the stored feed, not created", res)
	}
	if after, err := st.GetFeed(ctx, localURL); err != nil || !reflect.DeepEqual(before, after) {
		t.Errorf("feed changed from %+v to %+v (err %v)", before, after, err)
	}
	if got := requested(); len(got) != 0 {
		t.Errorf("requested %v, want nothing", got)
	}
	if !reflect.DeepEqual(*warned, []string{"feed_is_local"}) {
		t.Errorf("warnings = %v, want one feed_is_local", *warned)
	}

	for _, id := range []string{localURN, "file:///x", "urn:other"} {
		if _, err := app.Add(ctx, feedwatch.AddRequest{URL: id}); !errors.Is(err, core.ErrUsage) {
			t.Errorf("Add(%q) = %v, want a usage error", id, err)
		}
	}
}
