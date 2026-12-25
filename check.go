package feedwatch

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/andreswebs/feedwatch/core"
	"github.com/andreswebs/feedwatch/internal/poll"
	"github.com/andreswebs/feedwatch/internal/texttable"
	"github.com/andreswebs/feedwatch/store"
)

// CheckRequest selects the feeds to validate. An empty Feeds targets every
// active feed; naming feeds targets exactly those, by URL or alias, regardless
// of status. Tags narrows the active selection to a lane, matching poll's
// selection rules so the two commands answer "which feeds" identically.
type CheckRequest struct {
	Feeds []string `arg:"feed" variadic:"true"`
	Tags  []string `flag:"tag" values:"list" usage:"check only feeds carrying this tag (repeatable, or comma-separated); cannot be combined with named feeds"`
	Match string   `flag:"match" default:"all" usage:"multi-tag semantics: 'all' (default) or 'any'"`
}

// Validate reports whether the request is usable. Naming feeds and naming a lane
// are two different selections, so combining them is rejected rather than
// silently resolved in favor of one. An unknown feed reference is a
// store-resolution failure rather than a syntactic one, so it surfaces from
// Check.
func (r CheckRequest) Validate() error {
	_, err := r.filter()
	return err
}

// filter resolves the request into the store filter that narrows the targets,
// so Validate and Check state the rules once and cannot drift.
func (r CheckRequest) filter() (core.ListFilter, error) {
	if len(r.Tags) > 0 && len(r.Feeds) > 0 {
		return core.ListFilter{}, usageErr("--tag cannot be combined with named feeds; " +
			"name feeds to check exactly those, or use --tag to check a lane")
	}
	return tagFilter(r.Tags, r.Match)
}

// CheckFailure is one failed feed in the check envelope: the feed URL, its
// error category, the HTTP status when the category is http (omitted
// otherwise), and the human detail of the failure (always present). Hint names
// the setting to change when the failure has a specific remedy.
type CheckFailure struct {
	FeedURL  string        `json:"feed_url"`
	Category core.Category `json:"category"`
	Status   int           `json:"status,omitempty"`
	Message  string        `json:"message"`
	Hint     string        `json:"hint,omitempty"`
}

// CheckDeferral is one feed that was not requested, because its site had refused
// an earlier request of the same check.
type CheckDeferral struct {
	FeedURL string `json:"feed_url"`
}

// CheckResult is the check result envelope: how many feeds were checked, how
// many passed, how many failed, and one entry per failed feed. The passing
// count is named passed rather than ok to avoid colliding with the head's ok
// boolean. checked counts the feeds actually requested; a deferred feed is in no
// other count and does not affect the exit code. failures and deferrals are
// always present, empty ([]) when there are none.
type CheckResult struct {
	Head
	Checked   int             `json:"checked"`
	Passed    int             `json:"passed"`
	Failed    int             `json:"failed"`
	Failures  []CheckFailure  `json:"failures"`
	Deferred  int             `json:"deferred"`
	Deferrals []CheckDeferral `json:"deferrals"`
}

// MarshalJSON coalesces failures and deferrals so each always serializes as []
// rather than null.
func (r CheckResult) MarshalJSON() ([]byte, error) {
	type alias CheckResult
	a := alias(r)
	if a.Failures == nil {
		a.Failures = []CheckFailure{}
	}
	if a.Deferrals == nil {
		a.Deferrals = []CheckDeferral{}
	}
	return json.Marshal(a)
}

// RenderText is the optional human-text projection of the same values: the
// counts, then a table for each list that is not empty.
func (r CheckResult) RenderText(w io.Writer, _ bool) error {
	failures := texttable.Table{Name: "failures", Header: []string{"FEED_URL", "CATEGORY", "STATUS", "MESSAGE", "HINT"}}
	for _, f := range r.Failures {
		failures.Rows = append(failures.Rows, []string{
			f.FeedURL, string(f.Category), positiveCell(f.Status), f.Message, f.Hint,
		})
	}
	deferrals := texttable.Table{Name: "deferrals", Header: []string{"FEED_URL"}}
	for _, d := range r.Deferrals {
		deferrals.Rows = append(deferrals.Rows, []string{d.FeedURL})
	}
	return texttable.Report(w, []texttable.Field{
		{Name: "checked", Value: r.Checked},
		{Name: "passed", Value: r.Passed},
		{Name: "failed", Value: r.Failed},
		{Name: "deferred", Value: r.Deferred},
	}, failures, deferrals)
}

// ExitCode derives the process exit code from the outcome: 0 when nothing was
// checked or every feed passed, 2 when every feed failed, 3 when some passed
// and some failed.
func (r CheckResult) ExitCode() int {
	if r.Checked == 0 || r.Failed == 0 {
		return 0
	}
	if r.Failed == r.Checked {
		return 2
	}
	return 3
}

// Check fetches and parses each targeted feed and reports which ones are
// unusable, writing nothing: no items are stored and no feed's failure lifecycle
// advances, so it is the safe way to probe subscriptions. It is as polite as
// Poll: sites are checked concurrently, but the feeds of one site one at a time
// with the per-host delay between them, and once a site rate limits the check
// its remaining feeds are reported in Deferrals.
//
// A named feed that is not subscribed is a hard failure that aborts the whole
// check, since the caller asked about a feed that does not exist. A fetch or
// parse failure is per-feed result data instead: it is reported in Failures and
// never cancels the sibling checks.
func (a *App) Check(ctx context.Context, req CheckRequest) (CheckResult, error) {
	filter, err := req.filter()
	if err != nil {
		return CheckResult{}, err
	}
	st, err := a.resolveStore(ctx)
	if err != nil {
		return CheckResult{}, err
	}
	fetcher, err := a.resolveFetcher()
	if err != nil {
		return CheckResult{}, err
	}
	parser := a.resolveParser()

	feeds, err := checkTargets(ctx, st, req.Feeds, filter)
	if err != nil {
		return CheckResult{}, err
	}

	// Position-indexed slots keep the failures in feed-selection order however
	// the lanes interleave.
	checked := make([]bool, len(feeds))
	feedErrs := make([]*core.FeedError, len(feeds))
	lanes := poll.Lanes{Concurrency: a.cfg.Concurrency, PerHostDelay: a.cfg.PerHostDelay, Warn: a.warnf}
	deferrals := poll.RunLanes(ctx, lanes, feeds, func(ctx context.Context, i int, f core.Feed) poll.Verdict {
		checked[i] = true
		res, err := fetcher.Fetch(ctx, core.FetchRequest{URL: f.URL})
		if err == nil {
			_, err = parser.Parse(ctx, res.Body, f.URL)
		}
		if err != nil {
			feedErrs[i] = checkFeedError(f.URL, err)
		}
		return poll.VerdictFor(res, feedErrs[i])
	})

	res := CheckResult{Head: OKHead(), Deferred: len(deferrals)}
	for i, fe := range feedErrs {
		if checked[i] {
			res.Checked++
		}
		if fe == nil {
			continue
		}
		res.Failed++
		res.Failures = append(res.Failures, CheckFailure{
			FeedURL:  fe.FeedURL,
			Category: fe.Category,
			Status:   fe.Status,
			Message:  fe.Detail(),
			Hint:     failureHint(fe, nil),
		})
	}
	for _, d := range deferrals {
		res.Deferrals = append(res.Deferrals, CheckDeferral{FeedURL: d.Feed.URL})
	}
	res.Passed = res.Checked - res.Failed
	return res, nil
}

// checkTargets resolves the feeds a check targets: the named references, or the
// active fetched feeds the filter selects when none were named. An unresolvable
// reference, or one naming a local feed, propagates, so a typo aborts the check rather than silently
// narrowing it. Status filtering stays first, so a disabled feed carrying the
// lane's tag is still skipped.
func checkTargets(ctx context.Context, st store.Store, names []string, filter core.ListFilter) ([]core.Feed, error) {
	if len(names) == 0 {
		filter.Status = core.FeedActive
		filter.Source = core.SourceHTTP
		return st.ListFeeds(ctx, filter)
	}
	feeds := make([]core.Feed, 0, len(names))
	for _, ref := range names {
		f, err := st.GetFeed(ctx, ref)
		if err != nil {
			return nil, err
		}
		feeds = append(feeds, f)
	}
	if err := poll.RejectLocal(feeds); err != nil {
		return nil, err
	}
	return feeds, nil
}

// checkFeedError classifies a fetch or parse error as a *core.FeedError,
// extracting the existing one from the chain or falling back to network.
func checkFeedError(feedURL string, err error) *core.FeedError {
	var fe *core.FeedError
	if errors.As(err, &fe) {
		return fe
	}
	return core.NetworkErr(feedURL, err)
}
