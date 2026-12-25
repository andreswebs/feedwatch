package command

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andreswebs/feedwatch"
)

// The scenarios below are the acceptance tests of the 004-improvements
// requirements. They assert on decoded envelopes rather than goldens because
// server ports and due times differ between runs. Each envelope shape already
// has a golden of its own.

// site is an HTTP server that records every request it receives and answers
// with reply, or with a small feed when reply is nil.
type site struct {
	*httptest.Server
	// host replaces the loopback address in the site's URLs. A port does not
	// tell two sites apart, so a second site needs another name.
	host string

	mu       sync.Mutex
	requests []*http.Request
	reply    func(w http.ResponseWriter, r *http.Request, n int)
}

// newSite starts a site reached through host. reply also receives the number of
// requests so far, this one included.
func newSite(t *testing.T, host string, reply func(w http.ResponseWriter, r *http.Request, n int)) *site {
	t.Helper()
	s := &site{host: host, reply: reply}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests = append(s.requests, r)
		n := len(s.requests)
		s.mu.Unlock()
		if s.reply == nil {
			serveFeed(w, r)
			return
		}
		s.reply(w, r, n)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *site) authority() string {
	return s.host + s.URL[strings.LastIndex(s.URL, ":"):]
}

func (s *site) url(p string) string { return "http://" + s.authority() + p }

// taken returns the requests received since the last call.
func (s *site) taken() []*http.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	got := s.requests
	s.requests = nil
	return got
}

// serveFeed answers with a one-item feed whose item is named after the path.
func serveFeed(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/rss+xml")
	//nolint:gosec // G705: a test server echoing the test's own path into a feed.
	_, _ = fmt.Fprintf(w, `<rss version="2.0"><channel><title>t</title><item><guid isPermaLink="false">%[1]s</guid><title>%[1]s</title></item></channel></rss>`, r.URL.Path)
}

// session is a sequence of invocations against one store, with a clock the test
// moves by hand.
type session struct {
	t   *testing.T
	db  string
	now time.Time
}

func newSession(t *testing.T) *session {
	t.Helper()
	// The contract's dates are UTC whatever zone the machine is in.
	local := time.FixedZone("local", -3*60*60)
	return &session{t: t, db: tempDB(t), now: pollFixedTime().In(local)}
}

func (s *session) runIn(in io.Reader, wantCode int, args ...string) runResult {
	s.t.Helper()
	d := Deps{In: in, Clock: func() time.Time { return s.now }, Version: "1.2.3"}
	res := drive(s.t, d, append([]string{"--db", s.db, "--per-host-delay", "1ms"}, args...)...)
	if res.code != wantCode {
		s.t.Fatalf("%v: exit code = %d, want %d\nstdout: %s\nstderr: %s", args, res.code, wantCode, res.out, res.err)
	}
	return res
}

func (s *session) run(wantCode int, args ...string) runResult {
	s.t.Helper()
	return s.runIn(strings.NewReader(""), wantCode, args...)
}

// subscribe adds every URL without a request, so each is due and the servers
// have seen nothing.
func (s *session) subscribe(urls ...string) {
	s.t.Helper()
	var doc strings.Builder
	doc.WriteString(`<opml version="2.0"><body>`)
	for _, u := range urls {
		fmt.Fprintf(&doc, `<outline type="rss" text="" xmlUrl="%s"/>`, u)
	}
	doc.WriteString(`</body></opml>`)
	res := decode[feedwatch.ImportResult](s.t, s.runIn(strings.NewReader(doc.String()), 0, "import", "--no-validate", "-"))
	if res.Added != len(urls) {
		s.t.Fatalf("added = %d, want %d: %+v", res.Added, len(urls), res.Failed)
	}
}

func (s *session) poll(wantCode int, args ...string) (feedwatch.PollResult, runResult) {
	s.t.Helper()
	res := s.run(wantCode, append([]string{"poll"}, args...)...)
	return decode[feedwatch.PollResult](s.t, res), res
}

// feed returns how list shows one feed.
func (s *session) feed(url string) feedwatch.FeedView {
	s.t.Helper()
	for _, f := range decode[feedwatch.ListResult](s.t, s.run(0, "list")).Feeds {
		if f.URL == url {
			return f
		}
	}
	s.t.Fatalf("feed %s is not listed", url)
	return feedwatch.FeedView{}
}

// titles returns the titles items reports, sorted.
func (s *session) titles(args ...string) []string {
	s.t.Helper()
	got := []string{}
	for _, it := range decode[feedwatch.ItemsResult](s.t, s.run(0, append([]string{"items"}, args...)...)).Items {
		got = append(got, it.Title)
	}
	slices.Sort(got)
	return got
}

func decode[T any](t *testing.T, res runResult) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(res.out), &v); err != nil {
		t.Fatalf("decode stdout as JSON: %v\nstdout: %s", err, res.out)
	}
	return v
}

func refuse(w http.ResponseWriter, reset int) {
	w.Header().Set("X-RateLimit-Reset", strconv.Itoa(reset))
	w.WriteHeader(http.StatusTooManyRequests)
}

func TestAcceptanceThrottledSite(t *testing.T) {
	a := newSite(t, "127.0.0.1", func(w http.ResponseWriter, r *http.Request, _ int) {
		if r.URL.Path != "/1" {
			refuse(w, 60)
			return
		}
		serveFeed(w, r)
	})
	b := newSite(t, "localhost", nil)
	s := newSession(t)
	refused, deferred := a.url("/2"), a.url("/3")
	s.subscribe(a.url("/1"), refused, deferred, b.url("/4"))

	start := time.Now()
	res, out := s.poll(3)
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("poll took %s; it waited for the site", took)
	}
	if n := len(a.taken()); n != 2 {
		t.Errorf("site A received %d requests, want 2", n)
	}
	if res.Polled != 3 || res.Succeeded != 2 || res.Failed != 1 || res.Deferred != 1 {
		t.Errorf("polled/succeeded/failed/deferred = %d/%d/%d/%d, want 3/2/1/1", res.Polled, res.Succeeded, res.Failed, res.Deferred)
	}
	if len(res.Failures) != 1 || len(res.Deferrals) != 1 {
		t.Fatalf("envelope = %s", out.out)
	}
	if f := res.Failures[0]; f.FeedURL != refused || f.Status != 429 || f.RetryAfter < 55 || f.RetryAfter > 65 || f.Hint == "" {
		t.Errorf("failure = %+v, want a 429 for %s with retry_after near 60 and a hint", f, refused)
	}
	if d := res.Deferrals[0]; d.FeedURL != deferred || d.NextDue.Sub(s.now).Round(10*time.Second) != time.Minute {
		t.Errorf("deferral = %+v, want %s due about a minute after %s", d, deferred, s.now)
	}
	if _, offset := res.Deferrals[0].NextDue.Zone(); offset != 0 {
		t.Errorf("next_due = %s, want UTC", res.Deferrals[0].NextDue)
	}
	if f := s.feed(refused); f.Status != "active" || f.Failures != 0 || f.RateLimited != 1 || f.LastError == "" {
		t.Errorf("list shows %+v, want active, no failure counted, and a last error", f)
	}

	res, _ = s.poll(0)
	if n := len(a.taken()); n != 0 || res.Skipped != 4 || res.Polled != 0 {
		t.Errorf("an immediate poll sent %d requests, polled %d and skipped %d, want 0, 0 and 4", n, res.Polled, res.Skipped)
	}

	for i := 2; i <= 12; i++ {
		s.now = s.now.Add(70 * time.Second)
		res, out := s.poll(2)
		if n := len(a.taken()); n != 1 || res.Failed != 1 || res.Failures[0].FeedURL != refused || res.Deferred != 1 {
			t.Fatalf("refusal %d: %d requests, envelope %s", i, n, out.out)
		}
		warned := strings.Count(out.err, "feed_rate_limited")
		if want := map[bool]int{true: 1}[i == 10]; warned != want {
			t.Errorf("refusal %d: feed_rate_limited appears %d times, want %d: %s", i, warned, want, out.err)
		}
	}
	if f := s.feed(refused); f.Status != "active" || f.RateLimited != 12 || f.Failures != 0 {
		t.Errorf("list shows %+v after 12 refusals, want active and rate_limited 12", f)
	}
}

// TestAcceptanceForcedPollIgnoresAnEarlierCooldown covers a cooldown's reach: it
// ends with the run that observed it, so a forced poll asks the site again.
func TestAcceptanceForcedPollIgnoresAnEarlierCooldown(t *testing.T) {
	a := newSite(t, "127.0.0.1", func(w http.ResponseWriter, r *http.Request, n int) {
		if n == 1 {
			refuse(w, 60)
			return
		}
		serveFeed(w, r)
	})
	s := newSession(t)
	s.subscribe(a.url("/1"), a.url("/2"))

	if res, _ := s.poll(2); res.Failed != 1 || res.Deferred != 1 {
		t.Fatalf("failed/deferred = %d/%d, want 1/1", res.Failed, res.Deferred)
	}
	if res, _ := s.poll(0, "--force"); res.Succeeded != 2 || res.Deferred != 0 {
		t.Errorf("forced poll succeeded/deferred = %d/%d, want 2/0", res.Succeeded, res.Deferred)
	}
}

func TestAcceptanceExhaustedBudget(t *testing.T) {
	a := newSite(t, "127.0.0.1", func(w http.ResponseWriter, r *http.Request, _ int) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", "45")
		serveFeed(w, r)
	})
	s := newSession(t)
	s.subscribe(a.url("/1"), a.url("/2"))

	res, _ := s.poll(0)
	if res.Succeeded != 1 || res.Failed != 0 || res.Deferred != 1 {
		t.Errorf("succeeded/failed/deferred = %d/%d/%d, want 1/0/1", res.Succeeded, res.Failed, res.Deferred)
	}
	if got := a.taken(); len(got) != 1 || got[0].URL.Path != "/1" {
		t.Errorf("site received %d requests, want one for the first feed", len(got))
	}
	if got := s.titles(); !slices.Equal(got, []string{"/1"}) {
		t.Errorf("stored items = %q, want the first feed's", got)
	}
}

// TestNoCooldownWarningWithoutDeferrals covers both causes of a cooldown on the
// last feed of a site: a refusal, and a success that spends the request budget.
func TestNoCooldownWarningWithoutDeferrals(t *testing.T) {
	refused := newSite(t, "127.0.0.1", func(w http.ResponseWriter, _ *http.Request, _ int) { refuse(w, 60) })
	spent := newSite(t, "localhost", func(w http.ResponseWriter, r *http.Request, _ int) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", "60")
		serveFeed(w, r)
	})
	s := newSession(t)
	s.subscribe(refused.url("/a"), spent.url("/a"))

	res, raw := s.poll(3)
	if res.Failed != 1 || res.Succeeded != 1 || res.Deferred != 0 || res.Failures[0].RetryAfter != 60 {
		t.Errorf("poll = %s, want one refusal with retry_after 60, one success, no deferral", raw.out)
	}
	check := s.run(3, "check")
	for _, stderr := range []string{raw.err, check.err} {
		if strings.Contains(stderr, "site_cooldown") {
			t.Errorf("stderr = %q, want no site_cooldown", stderr)
		}
	}
}

func TestAcceptanceHostCredential(t *testing.T) {
	const secret = "t0ken"
	b := newSite(t, "localhost", nil)
	a := newSite(t, "127.0.0.1", func(w http.ResponseWriter, r *http.Request, _ int) {
		switch {
		case r.Header.Get("Authorization") != "Bearer "+secret:
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Path == "/moved":
			http.Redirect(w, r, b.url("/target"), http.StatusFound)
		default:
			serveFeed(w, r)
		}
	})
	s := newSession(t)
	var printed strings.Builder
	debug := func(code int, args ...string) runResult {
		t.Helper()
		res := s.run(code, append([]string{"--log-level", "debug", "--allow-private"}, args...)...)
		printed.WriteString(res.out + res.err)
		return res
	}

	t.Setenv("FEEDWATCH_HOST_HEADERS", a.authority()+"=Authorization: Bearer "+secret)
	debug(0, "add", a.url("/feed"))
	debug(0, "add", a.url("/moved"))
	if res := decode[feedwatch.PollResult](t, debug(0, "poll", "--force")); res.Succeeded != 2 {
		t.Errorf("succeeded = %d, want 2", res.Succeeded)
	}
	redirected := b.taken()
	if len(redirected) != 2 {
		t.Fatalf("host B received %d requests, want one for add and one for poll", len(redirected))
	}
	for _, r := range redirected {
		if got := r.Header.Values("Authorization"); len(got) != 0 {
			t.Errorf("host B received the Authorization header on %s", r.URL.Path)
		}
	}

	t.Setenv("FEEDWATCH_HOST_HEADERS", "")
	res := decode[feedwatch.PollResult](t, debug(2, "poll", a.url("/feed")))
	if len(res.Failures) != 1 || res.Failures[0].Status != 401 || !strings.Contains(res.Failures[0].Hint, "--host-header") {
		t.Errorf("failures = %+v, want a 401 whose hint names --host-header", res.Failures)
	}

	a.taken()
	debug(64, "--header", "Authorization: Bearer "+secret, "poll", "--force")
	if n := len(a.taken()); n != 0 {
		t.Errorf("%d requests were sent with a refused global credential", n)
	}

	if strings.Contains(printed.String(), secret) {
		t.Errorf("the credential was printed:\n%s", printed.String())
	}
	files, err := filepath.Glob(s.db + "*")
	if err != nil || len(files) == 0 {
		t.Fatalf("store files = %v, %v", files, err)
	}
	for _, name := range files {
		//nolint:gosec // G304: the store this test created.
		stored, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(stored, []byte(secret)) {
			t.Errorf("the credential is stored in %s", filepath.Base(name))
		}
	}
}

func TestAcceptanceIngestTwiceAndBackUp(t *testing.T) {
	const document = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <title>Source</title><id>urn:s</id><updated>2026-06-27T12:00:00Z</updated>
  <entry><id>urn:s:1</id><title>One</title><updated>2026-06-27T10:00:00Z</updated></entry>
  <entry><id>urn:s:2</id><title>Two</title><updated>2026-06-27T11:00:00Z</updated></entry>
  <entry><id>urn:s:3</id><title>Three</title><updated>2026-06-27T12:00:00Z</updated></entry>
</feed>`
	three := []string{"One", "Three", "Two"}
	// The local feed is named after a live address, so any request for it would
	// be recorded.
	a := newSite(t, "127.0.0.1", nil)
	local, fetched := a.url("/source"), a.url("/feed")
	s := newSession(t)
	ingest := func(code int, doc string) runResult {
		t.Helper()
		return s.runIn(strings.NewReader(doc), code, "ingest", local, "--create", "--alias", "source")
	}

	if res := decode[feedwatch.IngestResult](t, ingest(0, document)); res.Fetched != 3 || res.NewItems != 3 {
		t.Errorf("fetched/new_items = %d/%d, want 3/3", res.Fetched, res.NewItems)
	}
	if f := s.feed(local); f.Source != "local" || f.Alias != "source" {
		t.Errorf("list shows %+v, want a local feed named source", f)
	}
	if res := decode[feedwatch.IngestResult](t, ingest(0, document)); res.NewItems != 0 || res.Deduped != 3 {
		t.Errorf("second ingest new_items/deduped = %d/%d, want 0/3", res.NewItems, res.Deduped)
	}

	s.subscribe(fetched)
	s.poll(0, "--force")
	if got := a.taken(); len(got) != 1 || got[0].URL.Path != "/feed" {
		t.Errorf("a forced poll sent %d requests, want one, for the fetched feed", len(got))
	}
	if got := s.titles("--feed", "source"); !slices.Equal(got, three) {
		t.Errorf("items = %q, want %q", got, three)
	}
	ingest(65, "<!DOCTYPE html><html><body>Sign in</body></html>")
	if got := s.titles("--feed", "source"); !slices.Equal(got, three) {
		t.Errorf("items after a rejected page = %q, want %q", got, three)
	}
	s.run(64, "poll", "source", fetched)
	if n := len(a.taken()); n != 0 {
		t.Errorf("naming a local feed sent %d requests, want none", n)
	}

	backup := s.run(0, "export").out
	var outline string
	for line := range strings.Lines(backup) {
		if strings.Contains(line, "feedwatch-local") {
			outline = line
		}
	}
	if !strings.Contains(outline, `feedwatchId="`+local+`"`) || strings.Contains(outline, "xmlUrl") {
		t.Errorf("local outline = %q, want a feedwatchId and no xmlUrl", outline)
	}

	restored := newSession(t)
	res := decode[feedwatch.ImportResult](t, restored.runIn(strings.NewReader(backup), 0, "import", "-"))
	if res.Added != 2 || len(res.Failed) != 0 {
		t.Errorf("added = %d, failed = %+v, want 2 and none", res.Added, res.Failed)
	}
	for _, r := range a.taken() {
		if r.URL.Path == "/source" {
			t.Error("import requested the local feed")
		}
	}
	if f := restored.feed(local); f.Source != "local" || f.Alias != "source" {
		t.Errorf("restored as %+v, want a local feed named source", f)
	}
	if got := restored.titles("--feed", "source"); len(got) != 0 {
		t.Errorf("restored items = %q, want none", got)
	}
}

func TestAcceptanceCommasInValues(t *testing.T) {
	const entry = "Accept-Language: en, pt"
	a := newSite(t, "127.0.0.1", nil)
	comma, plain := a.url("/a,b.xml"), a.url("/c.xml")
	s := newSession(t)

	s.run(0, "--header", entry, "add", "--alias", "one", "--tag", "ai,news", comma)
	s.run(0, "add", "--header", entry, "--alias", "two", plain)
	got := a.taken()
	if len(got) != 2 {
		t.Fatalf("site received %d requests, want one per add", len(got))
	}
	for _, r := range got {
		if v := r.Header.Values("Accept-Language"); !slices.Equal(v, []string{"en, pt"}) {
			t.Errorf("%s: Accept-Language = %q, want one header with its comma", r.URL.Path, v)
		}
	}
	s.poll(0, "--force")

	for _, tt := range []struct {
		args, want []string
	}{
		{[]string{"--feed", comma}, []string{"/a,b.xml"}},
		{[]string{"--feed", "one,two"}, []string{}},
		{[]string{"--feed", "one", "--feed", "two"}, []string{"/a,b.xml", "/c.xml"}},
	} {
		if got := s.titles(tt.args...); !slices.Equal(got, tt.want) {
			t.Errorf("items %v = %q, want %q", tt.args, got, tt.want)
		}
	}

	joined, repeated := s.run(0, "list", "--tag", "ai,news").out, s.run(0, "list", "--tag", "ai", "--tag", "news").out
	if joined != repeated || !strings.Contains(joined, "a,b.xml") {
		t.Errorf("list --tag ai,news = %s\nlist --tag ai --tag news = %s", joined, repeated)
	}
	s.run(64, "list", "--tag", "ai,,news")

	separators := map[string]string{}
	for _, f := range decodeCommandSchema(t, s.run(0, "schema", "items").out).Flags {
		separators[f.Name] = f.Separator
	}
	for name, want := range map[string]string{"--tag": ",", "--fields": ",", "--feed": ""} {
		if got, ok := separators[name]; !ok || got != want {
			t.Errorf("separator of %s = %q (declared: %t), want %q", name, got, ok, want)
		}
	}
}

// TestScopeFileURLsAreRejected covers the boundary between ingest and the
// commands that make requests: only ingest reads a file.
func TestScopeFileURLsAreRejected(t *testing.T) {
	s := newSession(t)
	s.run(64, "add", "file:///x")
	s.run(64, "discover", "file:///x")
	doc := `<opml version="2.0"><body><outline type="rss" text="x" xmlUrl="file:///x"/></body></opml>`
	for _, flags := range [][]string{nil, {"--no-validate"}} {
		res := decode[feedwatch.ImportResult](t, s.runIn(strings.NewReader(doc), 0, append(append([]string{"import"}, flags...), "-")...))
		if res.Added != 0 || len(res.Failed) != 1 || res.Failed[0].XMLURL != "file:///x" {
			t.Errorf("import %v: added = %d, failed = %+v, want the entry refused", flags, res.Added, res.Failed)
		}
	}
}

// TestScopeEnvironmentVariables pins the environment the binary reads to the
// four variables it had before and the six this release adds.
func TestScopeEnvironmentVariables(t *testing.T) {
	var tree any
	if err := json.Unmarshal([]byte(runCLI(t, "1.2.3", "feedwatch", "schema").out), &tree); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case []any:
			for _, e := range v {
				walk(e)
			}
		case map[string]any:
			if names, ok := v["env"].([]any); ok {
				for _, n := range names {
					seen[n.(string)] = true
				}
			}
			for _, e := range v {
				walk(e)
			}
		}
	}
	walk(tree)

	got := []string{}
	for name := range seen {
		got = append(got, name)
	}
	slices.Sort(got)
	want := []string{
		"FEEDWATCH_CONCURRENCY", "FEEDWATCH_DB", "FEEDWATCH_FAILURE_THRESHOLD", "FEEDWATCH_FORMAT",
		"FEEDWATCH_HEADERS", "FEEDWATCH_HOST_HEADERS", "FEEDWATCH_MAX_BACKOFF", "FEEDWATCH_PER_HOST_DELAY",
		"FEEDWATCH_RETRY_ATTEMPTS", "FEEDWATCH_USER_AGENT",
	}
	if !slices.Equal(got, want) {
		t.Errorf("environment variables = %q, want %q", got, want)
	}
}
