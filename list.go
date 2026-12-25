package feedwatch

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"strconv"
	"strings"

	"github.com/andreswebs/feedwatch/core"
	"github.com/andreswebs/feedwatch/internal/texttable"
)

// ListRequest selects the subscriptions to report. An empty Tags reports every
// subscription; naming tags narrows to a lane, combined per Match. A lane is a
// property of the subscription, so it is filtered here rather than by the items
// use case, which narrows over item history instead.
type ListRequest struct {
	Tags  []string `flag:"tag" values:"list" usage:"tag to filter by (repeatable, or comma-separated); all feeds when omitted"`
	Match string   `flag:"match" default:"all" usage:"multi-tag semantics: 'all' (default) or 'any'"`
}

// Validate reports whether the request's tag selection is usable, returning a
// usage-category error naming the first problem. It resolves the request into a
// filter and discards it, so the rules are stated once in filter and validation
// cannot drift from resolution.
func (r ListRequest) Validate() error {
	_, err := r.filter()
	return err
}

// filter resolves the request into the store filter that narrows the listing.
func (r ListRequest) filter() (core.ListFilter, error) {
	return tagFilter(r.Tags, r.Match)
}

// ListResult is the list result envelope: one view per subscription.
type ListResult struct {
	Head
	Feeds []FeedView `json:"feeds"`
}

// MarshalJSON coalesces feeds so it always serializes as [] rather than null.
func (r ListResult) MarshalJSON() ([]byte, error) {
	type alias ListResult
	a := alias(r)
	if a.Feeds == nil {
		a.Feeds = []FeedView{}
	}
	return json.Marshal(a)
}

// FeedView is the agent-facing summary of one subscription: its canonical URL,
// optional alias, lane tags, lifecycle status, consecutive failure count, and
// last error. Tags are part of the contract rather than an optional extra, so
// the key is always present and an agent never has to tell "no tags" apart from
// a binary that predates them. Source is "http" for a fetched feed and "local"
// for one whose documents the caller supplies. RateLimited counts consecutive
// rate-limit responses, which are not failures and leave the status active, so
// it is the only sign of a feed being throttled.
type FeedView struct {
	URL         string   `json:"url"`
	Alias       string   `json:"alias,omitempty"`
	Interval    string   `json:"interval,omitempty"`
	Tags        []string `json:"tags"`
	Source      string   `json:"source"`
	Status      string   `json:"status"`
	Failures    int      `json:"failures"`
	RateLimited int      `json:"rate_limited"`
	LastError   string   `json:"last_error,omitempty"`
}

// MarshalJSON coalesces tags so it always serializes as [] rather than null.
// The view is nested in the list, enable, and disable envelopes, so the rule
// lives here rather than in each parent.
func (v FeedView) MarshalJSON() ([]byte, error) {
	type alias FeedView
	a := alias(v)
	if a.Tags == nil {
		a.Tags = []string{}
	}
	return json.Marshal(a)
}

// feedView projects a stored feed onto its agent-facing view. A zero interval
// means "use the configured default" and is reported as absent rather than as a
// literal zero duration. An empty source comes from a store that predates the
// field, where every feed is fetched.
func feedView(f core.Feed) FeedView {
	v := FeedView{
		URL:         f.URL,
		Alias:       f.Alias,
		Tags:        f.Tags,
		Source:      string(cmp.Or(f.Source, core.SourceHTTP)),
		Status:      string(f.Status),
		Failures:    f.FailureCount,
		RateLimited: f.RateLimitCount,
		LastError:   f.LastError,
	}
	if f.Interval > 0 {
		v.Interval = f.Interval.String()
	}
	return v
}

// List reports the subscriptions the request selects with their status, alias,
// tags, source, failure and rate-limit counts, and last error. An empty store, or a lane no feed
// carries, yields an empty list rather than an error.
func (a *App) List(ctx context.Context, req ListRequest) (ListResult, error) {
	filter, err := req.filter()
	if err != nil {
		return ListResult{}, err
	}
	st, err := a.resolveStore(ctx)
	if err != nil {
		return ListResult{}, err
	}

	feeds, err := st.ListFeeds(ctx, filter)
	if err != nil {
		return ListResult{}, err
	}

	res := ListResult{Head: OKHead(), Feeds: make([]FeedView, 0, len(feeds))}
	for _, f := range feeds {
		res.Feeds = append(res.Feeds, feedView(f))
	}
	return res, nil
}

// RenderText is the optional human-text projection of the same values: the
// subscriptions as an aligned table. A frontend may ignore it and read the
// struct fields directly. A dash stands in for an absent alias, interval, tag
// set, or last error so every column is present; status carries its own word, so no
// color is needed to convey meaning.
func (r ListResult) RenderText(w io.Writer, _ bool) error {
	return feedTable(r.Feeds...).Write(w)
}

// feedTable is the text form of subscriptions, shared by every command that
// reports one.
func feedTable(feeds ...FeedView) texttable.Table {
	t := texttable.Table{
		Name:   "feeds",
		Header: []string{"URL", "ALIAS", "INTERVAL", "TAGS", "SOURCE", "STATUS", "FAILURES", "RATE LIMITED", "LAST ERROR"},
	}
	for _, f := range feeds {
		t.Rows = append(t.Rows, []string{
			f.URL, f.Alias, f.Interval, strings.Join(f.Tags, ", "), f.Source, f.Status,
			strconv.Itoa(f.Failures), strconv.Itoa(f.RateLimited), f.LastError,
		})
	}
	return t
}

// dashIfEmpty renders an absent optional column as a dash so a text table stays
// rectangular and an empty value is visibly distinct from a missing column.
func dashIfEmpty(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
