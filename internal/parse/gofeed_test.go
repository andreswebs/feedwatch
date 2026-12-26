package parse_test

import (
	"context"
	"embed"
	"errors"
	"testing"
	"time"

	"github.com/andreswebs/feedwatch/core"
	"github.com/andreswebs/feedwatch/internal/parse"
)

//go:embed testdata
var fixtures embed.FS

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := fixtures.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return b
}

func TestParseRSS2(t *testing.T) {
	p := parse.New()
	pf, err := p.Parse(context.Background(), readFixture(t, "rss2.xml"), "https://blog.example/")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(pf.Items) != 2 {
		t.Fatalf("items = %d, want 2", len(pf.Items))
	}
	first := pf.Items[0]
	if first.Title != "First post" {
		t.Errorf("title = %q, want %q", first.Title, "First post")
	}
	if first.Link != "https://blog.example/first" {
		t.Errorf("link = %q", first.Link)
	}
	if first.GUID != "tag:blog.example,2026:first" {
		t.Errorf("guid = %q", first.GUID)
	}
	if first.Summary != "A short summary of the first post." {
		t.Errorf("summary = %q", first.Summary)
	}
	if want := []string{"go", "feeds"}; len(first.Categories) != 2 || first.Categories[0] != want[0] {
		t.Errorf("categories = %v, want %v", first.Categories, want)
	}
	if len(first.Enclosures) != 1 {
		t.Fatalf("enclosures = %d, want 1", len(first.Enclosures))
	}
	enc := first.Enclosures[0]
	if enc.URL != "https://blog.example/first.mp3" || enc.Type != "audio/mpeg" || enc.Length != 5768960 {
		t.Errorf("enclosure = %+v", enc)
	}
	if first.PublishedAt == nil || !first.PublishedAt.Equal(time.Date(2026, 6, 27, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("published_at = %v", first.PublishedAt)
	}
}

func TestParseRSS2TTL(t *testing.T) {
	p := parse.New()
	pf, err := p.Parse(context.Background(), readFixture(t, "rss2.xml"), "https://blog.example/")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if pf.TTL != 45*time.Minute {
		t.Errorf("ttl = %v, want 45m", pf.TTL)
	}
}

func TestParseAtom(t *testing.T) {
	p := parse.New()
	pf, err := p.Parse(context.Background(), readFixture(t, "atom.xml"), "https://atom.example/")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(pf.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(pf.Items))
	}
	it := pf.Items[0]
	if it.Title != "Atom entry one" {
		t.Errorf("title = %q", it.Title)
	}
	if it.GUID != "tag:atom.example,2026:one" {
		t.Errorf("guid = %q", it.GUID)
	}
	if it.Author != "Bob" {
		t.Errorf("author = %q, want Bob", it.Author)
	}
	if it.ContentHTML != `<p>Full <a href="/one">content</a>.</p>` {
		t.Errorf("content_html = %q", it.ContentHTML)
	}
	if it.Summary != "Summary of entry one." {
		t.Errorf("summary = %q", it.Summary)
	}
	if pf.TTL != 0 {
		t.Errorf("atom ttl = %v, want 0", pf.TTL)
	}
}

func TestParseJSONFeed(t *testing.T) {
	p := parse.New()
	pf, err := p.Parse(context.Background(), readFixture(t, "feed.json"), "https://json.example/")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(pf.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(pf.Items))
	}
	it := pf.Items[0]
	if it.Title != "JSON item one" {
		t.Errorf("title = %q", it.Title)
	}
	if it.GUID != "https://json.example/item-1" {
		t.Errorf("guid = %q", it.GUID)
	}
	if it.Author != "Carol" {
		t.Errorf("author = %q, want Carol", it.Author)
	}
}

func TestParseMalformedRecoverable(t *testing.T) {
	p := parse.New()
	pf, err := p.Parse(context.Background(), readFixture(t, "malformed.xml"), "https://sloppy.example/")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(pf.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(pf.Items))
	}
	if pf.Items[0].Title != "Recoverable post" {
		t.Errorf("title = %q", pf.Items[0].Title)
	}
}

func TestParseInvalidReturnsParseErr(t *testing.T) {
	p := parse.New()
	_, err := p.Parse(context.Background(), readFixture(t, "invalid.txt"), "https://bad.example/")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var fe *core.FeedError
	if !errors.As(err, &fe) {
		t.Fatalf("error is not *core.FeedError: %T", err)
	}
	if fe.Category != core.CatParse {
		t.Errorf("category = %q, want %q", fe.Category, core.CatParse)
	}
	if fe.FeedURL != "https://bad.example/" {
		t.Errorf("feed_url = %q", fe.FeedURL)
	}
}

func TestParseAtomPublishedFallsBackToUpdated(t *testing.T) {
	const doc = `<feed xmlns="http://www.w3.org/2005/Atom"><title>T</title>
<entry><id>a</id><updated>2026-01-02T03:04:05Z</updated></entry>
<entry><id>b</id><updated>2026-01-02T03:04:05Z</updated><published>2026-01-01T00:00:00Z</published></entry>
</feed>`
	pf, err := parse.New().Parse(context.Background(), []byte(doc), "https://atom.example/")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := []time.Time{
		time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	for i, w := range want {
		if got := pf.Items[i].PublishedAt; got == nil || !got.Equal(w) {
			t.Errorf("item %d published_at = %v, want %v", i, got, w)
		}
	}
}

func TestParseRDFItemIsIdentifiedByLink(t *testing.T) {
	const doc = `<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns="http://purl.org/rss/1.0/">
<channel rdf:about="https://rdf.example/"><title>T</title><link>https://rdf.example/</link></channel>
<item rdf:about="https://rdf.example/id/1"><title>One</title><link>https://rdf.example/1?from=rss</link></item>
<item rdf:about="https://rdf.example/id/2"><title>Two</title><link>https://rdf.example/2</link><guid>g2</guid></item>
</rdf:RDF>`
	pf, err := parse.New().Parse(context.Background(), []byte(doc), "https://rdf.example/feed")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	for i, want := range []string{"https://rdf.example/1?from=rss", "g2"} {
		if got := parse.DedupKey(pf.Items[i]); got != want {
			t.Errorf("item %d dedup key = %q, want %q", i, got, want)
		}
	}
}

func TestParseMislabeledRSSKeepsNonPermalinkGUID(t *testing.T) {
	const doc = `<rss version="1.0"><channel><title>T</title>
<item><title>One</title><link>https://rss.example/1</link><guid isPermaLink="false">g1</guid></item>
</channel></rss>`
	pf, err := parse.New().Parse(context.Background(), []byte(doc), "https://rss.example/feed")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := parse.DedupKey(pf.Items[0]); got != "g1" {
		t.Errorf("dedup key = %q, want g1", got)
	}
}

// A null where JSON Feed wants an object used to panic, which took a whole poll
// run down with it.
func TestParseJSONFeedNullsDoNotPanic(t *testing.T) {
	for _, items := range []string{
		`[null]`,
		`[{"id":"1","authors":[null]}]`,
		`[{"id":"1","attachments":[null]}]`,
	} {
		doc := `{"version":"https://jsonfeed.org/version/1.1","title":"T","items":` + items + `}`
		_, err := parse.New().Parse(context.Background(), []byte(doc), "https://json.example/feed")
		if fe := (*core.FeedError)(nil); err != nil && !errors.As(err, &fe) {
			t.Errorf("%s: err = %v, want a *core.FeedError", items, err)
		}
	}
}
