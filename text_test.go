package feedwatch_test

import (
	"io"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/andreswebs/feedwatch"
	"github.com/andreswebs/feedwatch/core"
)

type textRenderer interface {
	RenderText(w io.Writer, color bool) error
}

// renderLines renders v as text and collapses column padding, so a test states
// the cells and not their alignment.
func renderLines(t *testing.T, v any) string {
	t.Helper()
	r, ok := v.(textRenderer)
	if !ok {
		t.Fatalf("%T does not render its own text", v)
	}
	var b strings.Builder
	if err := r.RenderText(&b, false); err != nil {
		t.Fatal(err)
	}
	return regexp.MustCompile(` {2,}`).ReplaceAllString(b.String(), " | ")
}

func TestResultsRenderNestedValuesAsTables(t *testing.T) {
	const feed = "https://a.example/feed.xml"
	brt := time.FixedZone("BRT", -3*60*60)
	at := time.Date(2026, 1, 2, 0, 4, 5, 600, brt)
	const atText = "2026-01-02T03:04:05Z"

	items := []core.Item{{
		FeedURL: feed, Title: "Two\nlines", Link: "https://a.example/1", PublishedAt: &at, FetchedAt: at,
		Enclosures: []core.Enclosure{{URL: "https://a.example/1.mp3", Type: "audio/mpeg"}, {URL: "https://a.example/2.mp3"}},
	}, {FeedURL: feed}}
	itemTable := "\nitems:\n" +
		"PUBLISHED | FEED | TITLE | LINK\n" +
		atText + " | " + feed + " | Two lines | https://a.example/1\n" +
		"- | " + feed + " | - | -\n"
	fields := []string{"fetched_at", "enclosures"}
	projectedTable := "FEED_URL | FETCHED_AT | ENCLOSURES\n" +
		feed + " | " + atText + " | https://a.example/1.mp3, https://a.example/2.mp3\n" +
		feed + " | - | -\n"

	poll := feedwatch.PollResult{
		Polled: 3, Succeeded: 1, Failed: 2, Skipped: 4, Fetched: 5, NewItems: 2, Deduped: 3, Deferred: 1,
		Items: items,
		Failures: []feedwatch.PollFailure{
			{FeedURL: "https://b.example/", Category: core.CatHTTP, Status: 429, Message: "server returned HTTP 429", Hint: "slow down", RetryAfter: 60},
			{FeedURL: "https://c.example/", Category: core.CatNetwork, Message: "refused"},
		},
		Renamed:   []core.FeedRename{{From: "https://old.example/", To: "https://new.example/"}},
		Deferrals: []feedwatch.PollDeferral{{FeedURL: "https://d.example/", NextDue: at}},
	}
	pollCounts := "polled: 3\nsucceeded: 1\nfailed: 2\nskipped: 4\nfetched: 5\nnew_items: 2\ndeduped: 3\ndeferred: 1\n"
	pollRest := "\nfailures:\n" +
		"FEED_URL | CATEGORY | STATUS | RETRY_AFTER | MESSAGE | HINT\n" +
		"https://b.example/ | http | 429 | 60 | server returned HTTP 429 | slow down\n" +
		"https://c.example/ | network | - | - | refused | -\n" +
		"\nrenamed:\nFROM | TO\nhttps://old.example/ | https://new.example/\n" +
		"\ndeferrals:\nFEED_URL | NEXT_DUE\nhttps://d.example/ | " + atText + "\n"

	ingest := feedwatch.IngestResult{FeedURL: feed, Created: true, Fetched: 2, NewItems: 2, Items: items}
	ingestCounts := "feed_url: " + feed + "\ncreated: true\nfetched: 2\nnew_items: 2\ndeduped: 0\n"

	view := feedwatch.FeedView{URL: feed, Tags: []string{"ai", "news"}, Source: "http", Status: "active"}
	feedTable := "URL | ALIAS | INTERVAL | TAGS | SOURCE | STATUS | FAILURES | RATE LIMITED | LAST ERROR\n" +
		feed + " | - | - | ai, news | http | active | 0 | 0 | -\n"

	tests := map[string]struct {
		result any
		want   string
	}{
		"poll":           {poll, pollCounts + itemTable + pollRest},
		"poll projected": {poll.Project(fields), pollCounts + "\nitems:\n" + projectedTable + pollRest},
		"poll empty": {
			feedwatch.PollResult{},
			"polled: 0\nsucceeded: 0\nfailed: 0\nskipped: 0\nfetched: 0\nnew_items: 0\ndeduped: 0\ndeferred: 0\n",
		},
		"ingest":           {ingest, ingestCounts + itemTable},
		"ingest projected": {ingest.Project(fields), ingestCounts + "\nitems:\n" + projectedTable},
		"items projected":  {feedwatch.ItemsResult{Items: items}.Project(fields), projectedTable},
		"check": {
			feedwatch.CheckResult{
				Checked: 2, Passed: 1, Failed: 1, Deferred: 1,
				Failures:  []feedwatch.CheckFailure{{FeedURL: feed, Category: core.CatHTTP, Status: 401, Message: "server returned HTTP 401", Hint: "log in"}},
				Deferrals: []feedwatch.CheckDeferral{{FeedURL: "https://d.example/"}},
			},
			"checked: 2\npassed: 1\nfailed: 1\ndeferred: 1\n" +
				"\nfailures:\nFEED_URL | CATEGORY | STATUS | MESSAGE | HINT\n" +
				feed + " | http | 401 | server returned HTTP 401 | log in\n" +
				"\ndeferrals:\nFEED_URL\nhttps://d.example/\n",
		},
		"import": {
			feedwatch.ImportResult{Added: 1, Skipped: 2, Failed: []feedwatch.ImportFail{{Reason: "no address"}, {XMLURL: "file:///x", Reason: "not http"}}},
			"added: 1\nskipped: 2\n\nfailed:\nXMLURL | REASON\n- | no address\nfile:///x | not http\n",
		},
		"enable":  {feedwatch.EnableResult{Feed: view}, feedTable},
		"disable": {feedwatch.DisableResult{Feed: view}, feedTable},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := renderLines(t, tt.result); got != tt.want {
				t.Errorf("text =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}
