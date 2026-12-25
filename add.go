package feedwatch

import (
	"context"
	"errors"
	"net/url"
	"time"

	"github.com/andreswebs/feedwatch/core"
	"github.com/andreswebs/feedwatch/store"
)

// AddRequest names the feed to subscribe to, with an optional short alias and a
// minimum poll interval. A zero interval leaves the feed on the configured
// default.
type AddRequest struct {
	URL      string        `arg:"url"`
	Alias    string        `flag:"alias" usage:"short, unique name to reference the feed"`
	Interval time.Duration `flag:"interval" usage:"minimum poll interval; 0 uses the configured default"`
	Tags     []string      `flag:"tag" values:"list" usage:"tag to assign (repeatable, or comma-separated); omitted preserves existing tags on a re-add, given replaces them; use 'tag --clear' to remove every tag"`
}

// Validate rejects anything that is not an absolute http(s) URL, so add never
// guesses over the network. A bare host (no scheme) or a non-http scheme is a
// usage failure pointing the agent at discover for turning a homepage into a
// feed URL. Tag names are checked here too, before any fetch or store call, so
// an unusable tag never leaves a subscription behind.
func (r AddRequest) Validate() error {
	if !isAbsoluteHTTPURL(r.URL) {
		return usageErr("add requires an absolute http(s) feed URL; " +
			"run 'feedwatch discover <url>' to find a feed from a homepage")
	}
	return core.ValidateTags(r.Tags)
}

// AddResult is the add result envelope: the canonical feed URL, its alias and
// minimum poll interval when set, and whether this invocation created the
// subscription (false on an idempotent re-add).
type AddResult struct {
	Head
	URL      string   `json:"url"`
	Alias    string   `json:"alias,omitempty"`
	Interval string   `json:"interval,omitempty"`
	Tags     []string `json:"tags,omitempty"`
	Created  bool     `json:"created"`
}

// Add subscribes to an explicit feed URL in three steps: the URL is validated
// syntactically, proven to fetch and parse as a feed, and only then upserted. A
// bad URL, an unfetchable one, or a body that is not a feed is a usage-category
// failure that points at discover, so a subscription always names something add
// could prove is a feed. Adding an already-subscribed URL is an idempotent
// upsert of its alias and interval, reported with created false. Tags follow
// omitted-preserves, given-replaces: a re-add without any tag keeps the feed in
// its lanes, while a given set replaces the stored one outright.
//
// A URL that identifies a local feed is never requested: the feed is reported
// unchanged, whatever else the request asks for, with a feed_is_local advisory.
func (a *App) Add(ctx context.Context, req AddRequest) (AddResult, error) {
	if err := req.Validate(); err != nil {
		return AddResult{}, err
	}
	st, err := a.resolveStore(ctx)
	if err != nil {
		return AddResult{}, err
	}
	existing, found, err := findFeed(ctx, st, req.URL)
	if err != nil {
		return AddResult{}, err
	}
	// A local feed's identifier may look like a URL, but it must never be
	// requested, so this comes before the fetch.
	if found && existing.Source == core.SourceLocal {
		a.warnf("feed_is_local",
			"the feed is local and was left unchanged",
			"to fetch it instead, remove it with 'feedwatch rm' and add it again; its stored items are removed too",
			map[string]any{"feed_url": existing.URL})
		return addResult(existing, false), nil
	}

	fetcher, err := a.resolveFetcher()
	if err != nil {
		return AddResult{}, err
	}
	if err := validateParsesAsFeed(ctx, fetcher, a.resolveParser(), req.URL); err != nil {
		return AddResult{}, err
	}

	feed, err := st.AddFeed(ctx, core.Feed{
		URL:      req.URL,
		Alias:    req.Alias,
		Interval: req.Interval,
		Tags:     req.Tags,
	})
	if err != nil {
		return AddResult{}, err
	}

	// The upsert sets tags on create and leaves them alone on a re-add, so an
	// omitted --tag preserves the stored set. A given --tag replaces it on
	// either path through this one write.
	if len(req.Tags) > 0 {
		if err := st.SetTags(ctx, feed.URL, req.Tags); err != nil {
			return AddResult{}, err
		}
		if feed, err = st.GetFeed(ctx, feed.URL); err != nil {
			return AddResult{}, err
		}
	}

	return addResult(feed, !found), nil
}

func addResult(feed core.Feed, created bool) AddResult {
	res := AddResult{Head: OKHead(), URL: feed.URL, Alias: feed.Alias, Tags: feed.Tags, Created: created}
	if feed.Interval > 0 {
		res.Interval = feed.Interval.String()
	}
	return res
}

// isAbsoluteHTTPURL reports whether raw is an absolute http(s) URL with a host,
// the syntactic feed-URL test shared by add, discover, and OPML import.
func isAbsoluteHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// isAbsoluteURI reports whether raw is an absolute URI of any scheme, the test for
// a local feed's identifier, which is stored and compared but never requested.
func isAbsoluteURI(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme != ""
}

// validateParsesAsFeed fetches the URL and confirms the body parses as a feed.
// Both an unfetchable URL and a body that is not a feed (such as an HTML page)
// are reported as usage failures that point at discover, so add subscribes only
// to URLs it could prove are feeds.
func validateParsesAsFeed(ctx context.Context, f Fetcher, p Parser, feedURL string) error {
	res, err := f.Fetch(ctx, core.FetchRequest{URL: feedURL})
	if err != nil {
		// The wrapper is a usage error, whose class hint would hide the setting
		// that fixes the fetch.
		var remedy string
		if fe, ok := errors.AsType[*core.FeedError](err); ok {
			remedy = fe.Remedy
		}
		return &core.FeedError{
			FeedURL:  feedURL,
			Category: core.CatUsage,
			Message:  "could not fetch " + feedURL + " to validate it as a feed",
			Err:      err,
			Remedy:   remedy,
		}
	}
	if _, err := p.Parse(ctx, res.Body, feedURL); err != nil {
		return &core.FeedError{
			FeedURL:  feedURL,
			Category: core.CatUsage,
			Message:  feedURL + " does not parse as a feed; run 'feedwatch discover " + feedURL + "' to find its feeds",
			Err:      err,
		}
	}
	return nil
}

// findFeed looks a feed up by URL or alias, distinguishing a feed that is not
// subscribed (found is false) from a real store failure. A not-found GetFeed
// returns a usage-category *FeedError; any other error propagates.
func findFeed(ctx context.Context, st store.Store, ref string) (feed core.Feed, found bool, err error) {
	feed, err = st.GetFeed(ctx, ref)
	if err == nil {
		return feed, true, nil
	}
	var fe *core.FeedError
	if errors.As(err, &fe) && fe.Category == core.CatUsage {
		return core.Feed{}, false, nil
	}
	return core.Feed{}, false, err
}
