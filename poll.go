package feedwatch

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/andreswebs/feedwatch/core"
	"github.com/andreswebs/feedwatch/internal/poll"
	"github.com/andreswebs/feedwatch/internal/texttable"
)

// PollRequest selects the feeds to poll. An empty Feeds polls the feeds whose
// interval has elapsed; naming feeds polls exactly those, by URL or alias,
// regardless of schedule. Force polls every active feed, ignoring the schedule.
// Tags narrows the selection to a lane: it restricts the due feeds on their own
// cadence, or the active feeds under Force, so a lane is pollable from a timer
// without implying Force. Fields projects the reported new items to a subset of
// item fields, shrinking the envelope for scheduled callers that only need
// titles and links; it shapes output only and never affects storage or dedup.
//
// As on ItemsRequest, the projectable field names are enumerated in the usage
// text by the frontend, since a struct tag cannot compute them.
type PollRequest struct {
	Feeds  []string `arg:"feed" variadic:"true"`
	Force  bool     `flag:"force" alias:"all" usage:"poll every active feed, ignoring the schedule"`
	Tags   []string `flag:"tag" values:"list" usage:"poll only feeds carrying this tag (repeatable, or comma-separated); cannot be combined with named feeds"`
	Match  string   `flag:"match" default:"all" usage:"multi-tag semantics: 'all' (default) or 'any'"`
	Fields []string `flag:"fields" values:"list" usage:"project new items to a subset of item fields (repeatable, or comma-separated); full item when omitted"`
}

// Validate reports whether the request is usable. Naming feeds and naming a lane
// are two different selections, so combining them is rejected rather than
// silently resolved in favor of one. An unknown feed reference is a
// store-resolution failure rather than a syntactic one, so it surfaces from Poll.
func (r PollRequest) Validate() error {
	_, err := r.filter()
	return err
}

// filter resolves the request into the store filter that narrows the selection,
// so Validate and Poll state the rules once and cannot drift. It also checks
// the projection, so an unknown field is rejected before any feed is fetched.
func (r PollRequest) filter() (core.ListFilter, error) {
	if err := validateItemFields(r.Fields); err != nil {
		return core.ListFilter{}, err
	}
	if len(r.Tags) > 0 && len(r.Feeds) > 0 {
		return core.ListFilter{}, usageErr("--tag cannot be combined with named feeds; " +
			"name feeds to poll exactly those, or use --tag to poll a lane")
	}
	return tagFilter(r.Tags, r.Match)
}

// PollFailure is one failed feed in the poll envelope: the feed URL, its error
// category, the HTTP status when applicable, and a human message. Hint names the
// setting to change when the failure has a specific remedy. RetryAfter is set
// for a feed refused by rate limiting: the seconds until it is next due.
type PollFailure struct {
	FeedURL    string        `json:"feed_url"`
	Category   core.Category `json:"category"`
	Status     int           `json:"status,omitempty"`
	Message    string        `json:"message"`
	Hint       string        `json:"hint,omitempty"`
	RetryAfter int           `json:"retry_after,omitempty"`
}

// PollDeferral is one feed that was due but not requested, because its site had
// refused an earlier request of the same poll, and when it is next due.
type PollDeferral struct {
	FeedURL string    `json:"feed_url"`
	NextDue time.Time `json:"next_due"`
}

// PollResult is the poll result envelope: how many feeds were polled, succeeded,
// failed, and skipped, the count of items parsed from the wire (fetched), the
// count of newly-seen items (new_items), the count of wire items that were
// already known (deduped = fetched - new_items), the items themselves, one
// entry per failed feed, and one entry per feed renamed by a permanent redirect.
// failures and renamed are always present, empty ([]) when nothing failed or was
// renamed, so a partial failure or a feed identity change is observable from the
// result alone. deferrals, one entry per feed counted by deferred, is present the
// same way; a deferred feed is in no other count and does not affect the exit
// code.
type PollResult struct {
	Head
	Polled    int               `json:"polled"`
	Succeeded int               `json:"succeeded"`
	Failed    int               `json:"failed"`
	Skipped   int               `json:"skipped"`
	Fetched   int               `json:"fetched"`
	NewItems  int               `json:"new_items"`
	Deduped   int               `json:"deduped"`
	Items     []core.Item       `json:"items"`
	Failures  []PollFailure     `json:"failures"`
	Renamed   []core.FeedRename `json:"renamed"`
	Deferred  int               `json:"deferred"`
	Deferrals []PollDeferral    `json:"deferrals"`
}

// MarshalJSON coalesces the owned collections so items, failures, renamed,
// and deferrals always serialize as [] rather than null.
func (r PollResult) MarshalJSON() ([]byte, error) {
	type alias PollResult
	a := alias(r)
	if a.Items == nil {
		a.Items = []core.Item{}
	}
	if a.Failures == nil {
		a.Failures = []PollFailure{}
	}
	if a.Renamed == nil {
		a.Renamed = []core.FeedRename{}
	}
	if a.Deferrals == nil {
		a.Deferrals = []PollDeferral{}
	}
	return json.Marshal(a)
}

// Envelope selects the shape the request asked for: the projected envelope when
// Fields is set, otherwise the full one, mirroring ItemsRequest.Envelope.
func (r PollRequest) Envelope(res PollResult) any {
	if len(r.Fields) == 0 {
		return res
	}
	return res.Project(r.Fields)
}

// Project narrows the reported items to the requested fields, leaving every
// count, failure, rename, and deferral untouched. The always-on feed_url identity field is
// emitted regardless of whether it was requested.
func (r PollResult) Project(fields []string) ProjectedPollResult {
	return ProjectedPollResult{
		Head:      r.Head,
		Polled:    r.Polled,
		Succeeded: r.Succeeded,
		Failed:    r.Failed,
		Skipped:   r.Skipped,
		Fetched:   r.Fetched,
		NewItems:  r.NewItems,
		Deduped:   r.Deduped,
		Items:     projectItems(r.Items, fields),
		Failures:  r.Failures,
		Renamed:   r.Renamed,
		Deferred:  r.Deferred,
		Deferrals: r.Deferrals,
		fields:    fields,
	}
}

// ProjectedPollResult is the poll result envelope when a projection narrows the
// reported items to a subset of fields. Each item is a map of feed_url plus the
// requested fields; every other key matches PollResult. The unexported fields
// records the projection order for text rendering.
type ProjectedPollResult struct {
	Head
	Polled    int               `json:"polled"`
	Succeeded int               `json:"succeeded"`
	Failed    int               `json:"failed"`
	Skipped   int               `json:"skipped"`
	Fetched   int               `json:"fetched"`
	NewItems  int               `json:"new_items"`
	Deduped   int               `json:"deduped"`
	Items     []map[string]any  `json:"items" jsonschema:"opaque"`
	Failures  []PollFailure     `json:"failures"`
	Renamed   []core.FeedRename `json:"renamed"`
	Deferred  int               `json:"deferred"`
	Deferrals []PollDeferral    `json:"deferrals"`
	fields    []string
}

// MarshalJSON coalesces the owned collections so items, failures, renamed,
// and deferrals always serialize as [] rather than null.
func (r ProjectedPollResult) MarshalJSON() ([]byte, error) {
	type alias ProjectedPollResult
	a := alias(r)
	if a.Items == nil {
		a.Items = []map[string]any{}
	}
	if a.Failures == nil {
		a.Failures = []PollFailure{}
	}
	if a.Renamed == nil {
		a.Renamed = []core.FeedRename{}
	}
	if a.Deferrals == nil {
		a.Deferrals = []PollDeferral{}
	}
	return json.Marshal(a)
}

// RenderText is the optional human-text projection of the same values: the
// counts, then a table for each list that is not empty.
func (r PollResult) RenderText(w io.Writer, _ bool) error {
	return r.report(w, itemTable(r.Items))
}

// RenderText is PollResult.RenderText with the projected columns for items.
func (r ProjectedPollResult) RenderText(w io.Writer, _ bool) error {
	return PollResult{
		Polled:    r.Polled,
		Succeeded: r.Succeeded,
		Failed:    r.Failed,
		Skipped:   r.Skipped,
		Fetched:   r.Fetched,
		NewItems:  r.NewItems,
		Deduped:   r.Deduped,
		Failures:  r.Failures,
		Renamed:   r.Renamed,
		Deferred:  r.Deferred,
		Deferrals: r.Deferrals,
	}.report(w, projectedItemTable(r.Items, r.fields))
}

func (r PollResult) report(w io.Writer, items texttable.Table) error {
	failures := texttable.Table{
		Name:   "failures",
		Header: []string{"FEED_URL", "CATEGORY", "STATUS", "RETRY_AFTER", "MESSAGE", "HINT"},
	}
	for _, f := range r.Failures {
		failures.Rows = append(failures.Rows, []string{
			f.FeedURL, string(f.Category), positiveCell(f.Status), positiveCell(f.RetryAfter), f.Message, f.Hint,
		})
	}
	renamed := texttable.Table{Name: "renamed", Header: []string{"FROM", "TO"}}
	for _, m := range r.Renamed {
		renamed.Rows = append(renamed.Rows, []string{m.From, m.To})
	}
	deferrals := texttable.Table{Name: "deferrals", Header: []string{"FEED_URL", "NEXT_DUE"}}
	for _, d := range r.Deferrals {
		deferrals.Rows = append(deferrals.Rows, []string{d.FeedURL, timeCell(d.NextDue)})
	}
	return texttable.Report(w, []texttable.Field{
		{Name: "polled", Value: r.Polled},
		{Name: "succeeded", Value: r.Succeeded},
		{Name: "failed", Value: r.Failed},
		{Name: "skipped", Value: r.Skipped},
		{Name: "fetched", Value: r.Fetched},
		{Name: "new_items", Value: r.NewItems},
		{Name: "deduped", Value: r.Deduped},
		{Name: "deferred", Value: r.Deferred},
	}, items, failures, renamed, deferrals)
}

// positiveCell formats a number that is absent from the JSON when it is zero.
func positiveCell(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}

// ExitCode derives the process exit code from the outcome: 0 when nothing was
// polled or every polled feed succeeded, 2 when every polled feed failed, and 3
// when some succeeded and some failed. It agrees with the orchestrator's own
// derivation for every input, which a test pins.
func (r PollResult) ExitCode() int {
	if r.Polled == 0 || r.Failed == 0 {
		return 0
	}
	if r.Failed == r.Polled {
		return 2
	}
	return 3
}

// Poll fetches the targeted feeds, reports the items it had never seen before,
// and updates each feed's state: validators, schedule, and failure lifecycle. A
// feed that fails is result data, recorded in Failures and never cancelling its
// siblings; crossing the failure threshold auto-disables the feed and raises an
// advisory through the App's Warner.
//
// Poll can return a populated result alongside a non-nil error. That is the
// mid-persist case: some feeds' writes already committed before the store
// failed, so the result is a truthful partial envelope the caller should still
// render. res.Polled > 0 identifies it. When res.Polled == 0 the failure was
// early (an unreachable store, an unresolvable feed reference) and nothing was
// done, so the result must not be rendered.
func (a *App) Poll(ctx context.Context, req PollRequest) (PollResult, error) {
	filter, err := req.filter()
	if err != nil {
		return PollResult{}, err
	}
	st, err := a.resolveStore(ctx)
	if err != nil {
		return PollResult{}, err
	}
	fetcher, err := a.resolveFetcher()
	if err != nil {
		return PollResult{}, err
	}

	deps := poll.Deps{
		Store:            st,
		Fetcher:          fetcher,
		Parser:           a.resolveParser(),
		Clock:            a.clock,
		Concurrency:      a.cfg.Concurrency,
		PerHostDelay:     a.cfg.PerHostDelay,
		DefaultInterval:  a.cfg.DefaultInterval,
		FailureThreshold: a.cfg.FailureThreshold,
		MaxBackoff:       a.cfg.MaxBackoff,
		Warn:             a.warnf,
	}

	result, feedErrs, err := poll.Run(ctx, deps, req.Feeds, req.Force, filter)
	if err != nil && result.Polled == 0 {
		// Nothing was persisted, so there is no truthful envelope to hand back.
		return PollResult{}, err
	}
	return shapePollResult(result, feedErrs, a.clock()), err
}

// shapePollResult builds the result envelope from a poll outcome and its
// per-feed errors, shared by the success and mid-persist-failure paths so they
// cannot drift.
func shapePollResult(result poll.Result, feedErrs []*core.FeedError, now time.Time) PollResult {
	failures := make([]PollFailure, 0, len(feedErrs))
	for _, fe := range feedErrs {
		failures = append(failures, shapePollFailure(fe, result.RetryAt, now))
	}
	deferrals := make([]PollDeferral, 0, len(result.Deferrals))
	for _, d := range result.Deferrals {
		deferrals = append(deferrals, PollDeferral{FeedURL: d.FeedURL, NextDue: d.NextDue.UTC()})
	}

	return PollResult{
		Head:      OKHead(),
		Polled:    result.Polled,
		Succeeded: result.Polled - result.Failed,
		Failed:    result.Failed,
		Skipped:   result.Skipped,
		Fetched:   result.Fetched,
		NewItems:  result.NewItems,
		Deduped:   result.Deduped,
		Items:     result.Items,
		Failures:  failures,
		Renamed:   result.Renamed,
		Deferred:  len(deferrals),
		Deferrals: deferrals,
	}
}

// shapePollFailure renders one feed's failure.
func shapePollFailure(fe *core.FeedError, retryAt map[string]time.Time, now time.Time) PollFailure {
	f := PollFailure{
		FeedURL:  fe.FeedURL,
		Category: fe.Category,
		Status:   fe.Status,
		Message:  fe.Detail(),
	}
	var nextDue *time.Time
	if at, ok := retryAt[fe.FeedURL]; ok {
		nextDue = &at
		f.RetryAfter = max(1, int(poll.WaitSeconds(at.Sub(now))))
	}
	f.Hint = failureHint(fe, nextDue)
	return f
}

// failureHint returns the specific remedy for a feed's failure, or "" when it
// has none. It is derived from the status first, so it is present with a
// caller-supplied Fetcher too, and can state when a rate-limited feed is next
// due.
func failureHint(fe *core.FeedError, nextDue *time.Time) string {
	if fe.Category == core.CatHTTP {
		status := fe.Status
		if fe.RateLimited() {
			status = http.StatusTooManyRequests
		}
		if hint := core.RemediationHint(status, nextDue); hint != "" {
			return hint
		}
	}
	return fe.Remedy
}
