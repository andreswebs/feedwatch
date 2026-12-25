package feedwatch_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/quick"

	"github.com/andreswebs/feedwatch"
	"github.com/andreswebs/feedwatch/core"
)

const notes = "urn:example:notes"

const threeEntries = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <title>Notes</title><id>urn:example:notes</id><updated>2026-06-27T12:00:00Z</updated>
  <entry><id>urn:n:1</id><title>One</title><link href="http://example.com/1"/><updated>2026-06-27T10:00:00Z</updated></entry>
  <entry><id>urn:n:2</id><title>Two</title><link href="http://example.com/2"/><updated>2026-06-27T11:00:00Z</updated></entry>
  <entry><id>urn:n:3</id><title>Three</title><updated>2026-06-27T12:00:00Z</updated></entry>
</feed>`

// noFetch fails the test on any request, since ingest must never send one.
type noFetch struct{ t *testing.T }

func (f noFetch) Fetch(_ context.Context, req core.FetchRequest) (core.FetchResult, error) {
	f.t.Errorf("a request was sent for %q", req.URL)
	return core.FetchResult{}, errors.New("no network")
}

// newIngestApp builds an App over a real store with the shipped parser and a
// fixed clock.
func newIngestApp(t *testing.T) *feedwatch.App {
	t.Helper()
	cfg := feedwatch.Defaults()
	cfg.Store = filepath.Join(t.TempDir(), "feedwatch.db")
	app, err := feedwatch.New(cfg, feedwatch.WithClock(fixedTestTime), feedwatch.WithFetcher(noFetch{t}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	return app
}

func mustIngest(t *testing.T, app *feedwatch.App, req feedwatch.IngestRequest, doc string) feedwatch.IngestResult {
	t.Helper()
	res, err := app.Ingest(context.Background(), req, strings.NewReader(doc))
	if err != nil {
		t.Fatalf("Ingest(%+v): %v", req, err)
	}
	return res
}

func itemsOf(t *testing.T, app *feedwatch.App, feed string) []core.Item {
	t.Helper()
	res, err := app.Items(context.Background(), feedwatch.ItemsRequest{Feeds: []string{feed}})
	if err != nil {
		t.Fatal(err)
	}
	return res.Items
}

func feedViews(t *testing.T, app *feedwatch.App) []feedwatch.FeedView {
	t.Helper()
	res, err := app.List(context.Background(), feedwatch.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return res.Feeds
}

func TestIngestCreatesThenDeduplicates(t *testing.T) {
	app := newIngestApp(t)
	req := feedwatch.IngestRequest{Feed: notes, Create: true, Alias: "notes", Tags: []string{"b", "a"}}

	res := mustIngest(t, app, req, threeEntries)
	if !res.OK || !res.Created || res.FeedURL != notes || res.Fetched != 3 || res.NewItems != 3 || res.Deduped != 0 || len(res.Items) != 3 {
		t.Errorf("first ingest = %+v, want a created feed with 3 new items", res)
	}
	views := feedViews(t, app)
	if len(views) != 1 || views[0].Source != "local" || views[0].Alias != "notes" || !slices.Equal(views[0].Tags, []string{"a", "b"}) {
		t.Errorf("feeds = %+v, want one local feed with its alias and tags", views)
	}
	before := itemsOf(t, app, notes)

	again := mustIngest(t, app, feedwatch.IngestRequest{Feed: "notes", Create: true, Alias: "other", Tags: []string{"z"}}, threeEntries)
	if again.Created || again.FeedURL != notes || again.Fetched != 3 || again.NewItems != 0 || again.Deduped != 3 || len(again.Items) != 0 {
		t.Errorf("second ingest = %+v, want nothing new", again)
	}
	if !reflect.DeepEqual(itemsOf(t, app, notes), before) {
		t.Error("the second ingest changed the stored items")
	}
	if !reflect.DeepEqual(feedViews(t, app), views) {
		t.Error("the second ingest changed the feed")
	}
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("cmd", "qafixtures", "feeds", name)) //nolint:gosec // G304: fixture names come from the tests in this file
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestIngestAcceptsEveryFormat(t *testing.T) {
	for name, title := range map[string]string{
		"rss20.xml": "", "rss10.xml": "RDF item one", "rss091.xml": "", "atom.xml": "Atom entry one", "jsonfeed.json": "",
		"latin1.xml": "Café item", "utf16le-bom.xml": "UTF-16 item",
	} {
		t.Run(name, func(t *testing.T) {
			res := mustIngest(t, newIngestApp(t), feedwatch.IngestRequest{Feed: notes, Create: true}, fixture(t, name))
			if res.Fetched == 0 || res.NewItems != res.Fetched {
				t.Errorf("result = %+v, want every item new", res)
			}
			if title != "" && !slices.ContainsFunc(res.Items, func(it core.Item) bool { return it.Title == title }) {
				t.Errorf("items = %+v, want one titled %q", res.Items, title)
			}
		})
	}
}

// shuffledDoc is a fixture document whose entries were permuted and some of them
// repeated.
type shuffledDoc string

var fixtureEntries = map[string]*regexp.Regexp{
	"atom.xml":      regexp.MustCompile(`(?s)<entry>.*?</entry>`),
	"rss20.xml":     regexp.MustCompile(`(?s)<item>.*?</item>`),
	"jsonfeed.json": nil,
}

func (shuffledDoc) Generate(r *rand.Rand, _ int) reflect.Value {
	names := []string{"atom.xml", "rss20.xml", "jsonfeed.json"}
	name := names[r.Intn(len(names))]
	raw, err := os.ReadFile(filepath.Join("cmd", "qafixtures", "feeds", name)) //nolint:gosec // G304: fixture names come from the tests in this file
	if err != nil {
		panic(err)
	}
	if re := fixtureEntries[name]; re != nil {
		entries := re.FindAllString(string(raw), -1)
		first := strings.Index(string(raw), entries[0])
		rest := re.ReplaceAllString(string(raw[first:]), "")
		return reflect.ValueOf(shuffledDoc(string(raw[:first]) + strings.Join(shuffle(r, entries), "\n") + rest))
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		panic(err)
	}
	doc["items"] = shuffle(r, doc["items"].([]any))
	out, err := json.Marshal(doc)
	if err != nil {
		panic(err)
	}
	return reflect.ValueOf(shuffledDoc(out))
}

func shuffle[T any](r *rand.Rand, in []T) []T {
	out := slices.Clone(in)
	for range r.Intn(4) {
		out = append(out, in[r.Intn(len(in))])
	}
	r.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out
}

// TestIngestIsIdempotent ingests each document twice into a feed of its own.
//
// **Feature: 004-improvements, Property 14: For all parseable feed documents d,
// ingesting d twice into the same local feed reports new_items == 0 and deduped ==
// fetched on the second run, and the set of stored items after the second run
// equals the set after the first.**
func TestIngestIsIdempotent(t *testing.T) {
	app := newIngestApp(t)
	n := 0
	prop := func(doc shuffledDoc) bool {
		n++
		req := feedwatch.IngestRequest{Feed: fmt.Sprintf("urn:example:%d", n), Create: true}
		first := mustIngest(t, app, req, string(doc))
		stored := itemsOf(t, app, req.Feed)
		second := mustIngest(t, app, req, string(doc))
		return first.Fetched > 0 && first.NewItems == len(stored) &&
			second.NewItems == 0 && second.Deduped == second.Fetched && second.Fetched == first.Fetched &&
			reflect.DeepEqual(itemsOf(t, app, req.Feed), stored)
	}
	if err := quick.Check(prop, &quick.Config{MaxCount: 200}); err != nil {
		t.Error(err)
	}
}

// unread fails the test if the document is read.
type unread struct{ t *testing.T }

func (u unread) Read([]byte) (int, error) {
	u.t.Error("the document was read")
	return 0, io.EOF
}

func TestIngestUsageErrors(t *testing.T) {
	const fetched = "https://a.example/feed"
	for name, tt := range map[string]struct {
		req  feedwatch.IngestRequest
		hint string
	}{
		"no feed":              {req: feedwatch.IngestRequest{}},
		"unknown feed":         {feedwatch.IngestRequest{Feed: notes}, "--create"},
		"fetched feed":         {req: feedwatch.IngestRequest{Feed: fetched}},
		"fetched, with create": {req: feedwatch.IngestRequest{Feed: fetched, Create: true}},
		"not a URI":            {req: feedwatch.IngestRequest{Feed: "not a uri", Create: true}},
		"unknown field":        {req: feedwatch.IngestRequest{Feed: notes, Create: true, Fields: []string{"titel"}}},
		"bad tag":              {req: feedwatch.IngestRequest{Feed: notes, Create: true, Tags: []string{"a b"}}},
		"alias, no create":     {req: feedwatch.IngestRequest{Feed: notes, Alias: "x"}},
		"tag, no create":       {req: feedwatch.IngestRequest{Feed: notes, Tags: []string{"x"}}},
	} {
		t.Run(name, func(t *testing.T) {
			app, st, _ := newPollApp(t, nil, nil, pollFeed{url: fetched})
			_, err := app.Ingest(context.Background(), tt.req, unread{t})
			if !errors.Is(err, core.ErrUsage) {
				t.Fatalf("err = %v, want a usage error", err)
			}
			if fe, ok := errors.AsType[*core.FeedError](err); !ok || !strings.Contains(fe.Hint(), tt.hint) {
				t.Errorf("err = %v, want a hint naming %q", err, tt.hint)
			}
			feeds, err := st.ListFeeds(context.Background(), core.ListFilter{})
			if err != nil || len(feeds) != 1 {
				t.Errorf("feeds = %+v, err = %v, want only the seeded one", feeds, err)
			}
		})
	}
}

func TestIngestAcceptsAnyScheme(t *testing.T) {
	for _, id := range []string{"urn:example:feed", "file:///x", "https://example.com/feed"} {
		if res := mustIngest(t, newIngestApp(t), feedwatch.IngestRequest{Feed: id, Create: true}, threeEntries); res.FeedURL != id {
			t.Errorf("feed_url = %q, want %q", res.FeedURL, id)
		}
	}
}

func TestIngestUnparseableDocumentWritesNothing(t *testing.T) {
	ctx := context.Background()
	app := newIngestApp(t)
	for _, doc := range []string{"<!DOCTYPE html><html><body>hi</body></html>", ""} {
		_, err := app.Ingest(ctx, feedwatch.IngestRequest{Feed: notes, Create: true}, strings.NewReader(doc))
		if !errors.Is(err, core.ErrDataInvalid) {
			t.Errorf("Ingest(%.20q) = %v, want ErrDataInvalid", doc, err)
		}
	}
	if views := feedViews(t, app); len(views) != 0 {
		t.Errorf("feeds = %+v, want none", views)
	}

	mustIngest(t, app, feedwatch.IngestRequest{Feed: notes, Create: true}, threeEntries)
	before := feedViews(t, app)
	if _, err := app.Ingest(ctx, feedwatch.IngestRequest{Feed: notes}, strings.NewReader("nope")); !errors.Is(err, core.ErrDataInvalid) {
		t.Errorf("err = %v, want ErrDataInvalid", err)
	}
	if after := feedViews(t, app); !reflect.DeepEqual(before, after) {
		t.Errorf("feed changed from %+v to %+v", before, after)
	}
	if got := itemsOf(t, app, notes); len(got) != 3 {
		t.Errorf("%d items stored, want 3", len(got))
	}
}

func TestIngestBaseURLIsAFallback(t *testing.T) {
	const base = "https://base.example/dir/"
	doc := `<feed xmlns="http://www.w3.org/2005/Atom"><title>n</title><id>x</id>%s<entry><id>1</id><title>One</title></entry></feed>`
	for name, tt := range map[string]struct{ base, link, want string }{
		"no link anywhere": {base, "", base},
		"document link":    {base, `<link href="https://site.example/"/>`, "https://site.example/"},
		"no base, no link": {"", "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			res := mustIngest(t, newIngestApp(t), feedwatch.IngestRequest{Feed: notes, Create: true, BaseURL: tt.base}, fmt.Sprintf(doc, tt.link))
			if len(res.Items) != 1 || res.Items[0].BaseURL != tt.want {
				t.Errorf("items = %+v, want base_url %q", res.Items, tt.want)
			}
		})
	}
}

func TestIngestEnvelopeProjectsOnlyTheItems(t *testing.T) {
	app := newIngestApp(t)
	req := feedwatch.IngestRequest{Feed: notes, Create: true, Fields: []string{"title"}}
	res := mustIngest(t, app, req, threeEntries)

	full, projected := jsonObject(t, res), jsonObject(t, req.Envelope(res))
	want := map[string]any{"feed_url": notes, "title": "One"}
	if got := projected["items"].([]any); len(got) != 3 || !reflect.DeepEqual(got[0], want) {
		t.Errorf("projected items = %v, want 3 like %v", got, want)
	}
	delete(full, "items")
	delete(projected, "items")
	if !reflect.DeepEqual(full, projected) {
		t.Errorf("projection changed more than the items: %v, want %v", projected, full)
	}
	for _, v := range []any{feedwatch.IngestResult{}, feedwatch.ProjectedIngestResult{}} {
		if items, ok := jsonObject(t, v)["items"].([]any); !ok || len(items) != 0 {
			t.Errorf("%T with no items does not serialize items as []", v)
		}
	}
}

// TestLocalFeedLifecycle runs the use cases that ignore a feed's source.
func TestLocalFeedLifecycle(t *testing.T) {
	ctx := context.Background()
	app := newIngestApp(t)
	mustIngest(t, app, feedwatch.IngestRequest{Feed: notes, Create: true, Alias: "notes"}, threeEntries)

	if _, err := app.Tag(ctx, feedwatch.TagRequest{Ref: "notes", Add: []string{"lane"}}); err != nil {
		t.Errorf("Tag: %v", err)
	}
	if res, err := app.Tags(ctx, feedwatch.TagsRequest{}); err != nil || len(res.Tags) != 1 {
		t.Errorf("Tags = %+v, %v, want one", res, err)
	}
	if res, err := app.Items(ctx, feedwatch.ItemsRequest{Tags: []string{"lane"}}); err != nil || len(res.Items) != 3 {
		t.Errorf("Items by tag = %d, %v, want 3", len(res.Items), err)
	}
	if _, err := app.Disable(ctx, feedwatch.DisableRequest{Ref: "notes"}); err != nil {
		t.Errorf("Disable: %v", err)
	}
	if res := mustIngest(t, app, feedwatch.IngestRequest{Feed: "notes"}, threeEntries); res.Deduped != 3 {
		t.Errorf("ingest into a disabled feed = %+v", res)
	}
	if v := feedViews(t, app); v[0].Status != "disabled" {
		t.Errorf("an ingest changed the status to %q", v[0].Status)
	}
	if res, err := app.Enable(ctx, feedwatch.EnableRequest{Ref: "notes"}); err != nil || res.Feed.Source != "local" {
		t.Errorf("Enable = %+v, %v", res, err)
	}
	keep := 1
	if _, err := app.Prune(ctx, feedwatch.PruneRequest{MaxItems: &keep}); err != nil || len(itemsOf(t, app, notes)) != keep {
		t.Errorf("Prune = %v with %d items left, want %d", err, len(itemsOf(t, app, notes)), keep)
	}
	if res, err := app.Remove(ctx, feedwatch.RemoveRequest{Ref: "notes"}); err != nil || !slices.Equal(res.Removed, []string{notes}) {
		t.Errorf("Remove = %+v, %v", res, err)
	}
}
