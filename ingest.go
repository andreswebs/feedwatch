package feedwatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/andreswebs/feedwatch/core"
	"github.com/andreswebs/feedwatch/internal/fetch"
	"github.com/andreswebs/feedwatch/internal/parse"
	"github.com/andreswebs/feedwatch/internal/texttable"
	"github.com/andreswebs/feedwatch/store"
)

// IngestRequest names the local feed a caller-supplied document belongs to, by
// identifier or alias. Create makes the feed when it does not exist, with Alias
// and Tags; both are ignored when the feed already exists, and are an error
// without Create. BaseURL becomes an item's base URL only when neither the item
// nor the document declares a link. Fields projects the reported new items, as in
// PollRequest.
//
// File is for a command frontend, which opens it and passes the content to
// Ingest. Ingest itself never reads it.
type IngestRequest struct {
	Feed    string   `arg:"feed"`
	File    string   `flag:"file" usage:"read the document from FILE instead of standard input"`
	Create  bool     `flag:"create" usage:"create the feed as a local feed when it does not exist"`
	Alias   string   `flag:"alias" usage:"alias for a created feed"`
	Tags    []string `flag:"tag" values:"list" usage:"tag for a created feed (repeatable, or comma-separated)"`
	BaseURL string   `flag:"base-url" usage:"base URL for relative links in the document"`
	Fields  []string `flag:"fields" values:"list" usage:"project new items to a subset of item fields (repeatable, or comma-separated)"`
}

// Validate reports whether the request is usable on its own, returning a
// usage-category error naming the first problem. Whether the feed exists and may
// be ingested into is only known to Ingest.
func (r IngestRequest) Validate() error {
	if r.Feed == "" {
		return usageErr("ingest requires a feed identifier or alias")
	}
	if err := validateItemFields(r.Fields); err != nil {
		return err
	}
	if !r.Create && (r.Alias != "" || len(r.Tags) > 0) {
		return usageErr("--alias and --tag apply only to a feed created with --create")
	}
	return core.ValidateTags(r.Tags)
}

// Envelope selects the shape the request asked for, mirroring
// PollRequest.Envelope.
func (r IngestRequest) Envelope(res IngestResult) any {
	if len(r.Fields) == 0 {
		return res
	}
	return res.Project(r.Fields)
}

// IngestResult is the ingest result envelope: the feed's identifier, whether this
// invocation created it, the count of items in the document (fetched), how many
// were seen for the first time (new_items), how many were already known (deduped
// = fetched - new_items), and the new items themselves.
type IngestResult struct {
	Head
	FeedURL  string      `json:"feed_url"`
	Created  bool        `json:"created"`
	Fetched  int         `json:"fetched"`
	NewItems int         `json:"new_items"`
	Deduped  int         `json:"deduped"`
	Items    []core.Item `json:"items"`
}

// MarshalJSON coalesces items so it always serializes as [] rather than null.
func (r IngestResult) MarshalJSON() ([]byte, error) {
	type alias IngestResult
	a := alias(r)
	if a.Items == nil {
		a.Items = []core.Item{}
	}
	return json.Marshal(a)
}

// Project narrows the reported items to the requested fields, leaving every other
// key untouched.
func (r IngestResult) Project(fields []string) ProjectedIngestResult {
	return ProjectedIngestResult{
		Head:     r.Head,
		FeedURL:  r.FeedURL,
		Created:  r.Created,
		Fetched:  r.Fetched,
		NewItems: r.NewItems,
		Deduped:  r.Deduped,
		Items:    projectItems(r.Items, fields),
		fields:   fields,
	}
}

// ProjectedIngestResult is the ingest result envelope when a projection narrows
// the reported items. Each item is a map of feed_url plus the requested fields;
// every other key matches IngestResult. The unexported fields records the
// projection order for text rendering.
type ProjectedIngestResult struct {
	Head
	FeedURL  string           `json:"feed_url"`
	Created  bool             `json:"created"`
	Fetched  int              `json:"fetched"`
	NewItems int              `json:"new_items"`
	Deduped  int              `json:"deduped"`
	Items    []map[string]any `json:"items" jsonschema:"opaque"`
	fields   []string
}

// MarshalJSON coalesces items so it always serializes as [] rather than null.
func (r ProjectedIngestResult) MarshalJSON() ([]byte, error) {
	type alias ProjectedIngestResult
	a := alias(r)
	if a.Items == nil {
		a.Items = []map[string]any{}
	}
	return json.Marshal(a)
}

// RenderText is the optional human-text projection of the same values: the
// counts, then the new items as a table when there are any.
func (r IngestResult) RenderText(w io.Writer, _ bool) error {
	return r.report(w, itemTable(r.Items))
}

// RenderText is IngestResult.RenderText with the projected columns for items.
func (r ProjectedIngestResult) RenderText(w io.Writer, _ bool) error {
	return IngestResult{
		FeedURL:  r.FeedURL,
		Created:  r.Created,
		Fetched:  r.Fetched,
		NewItems: r.NewItems,
		Deduped:  r.Deduped,
	}.report(w, projectedItemTable(r.Items, r.fields))
}

func (r IngestResult) report(w io.Writer, items texttable.Table) error {
	return texttable.Report(w, []texttable.Field{
		{Name: "feed_url", Value: r.FeedURL},
		{Name: "created", Value: r.Created},
		{Name: "fetched", Value: r.Fetched},
		{Name: "new_items", Value: r.NewItems},
		{Name: "deduped", Value: r.Deduped},
	}, items)
}

// Ingest records the feed document read from doc against a local feed, decoding,
// normalizing, and deduplicating it as Poll does a fetched one, and reports the
// items never seen before. Nothing is ever requested: a local feed's identifier
// is an opaque name.
//
// The document is parsed before anything is written, so one that is not a feed
// (an error wrapping core.ErrDataInvalid) stores nothing, creates no feed, and
// does not count as a failure of the feed. Naming a fetched feed, or one that does
// not exist without Create, is a usage error raised before doc is read.
func (a *App) Ingest(ctx context.Context, req IngestRequest, doc io.Reader) (IngestResult, error) {
	if err := req.Validate(); err != nil {
		return IngestResult{}, err
	}
	st, err := a.resolveStore(ctx)
	if err != nil {
		return IngestResult{}, err
	}
	feed, found, err := findFeed(ctx, st, req.Feed)
	if err != nil {
		return IngestResult{}, err
	}
	if err := ingestable(req, feed, found); err != nil {
		return IngestResult{}, err
	}

	items, err := a.readDocument(ctx, doc, req.BaseURL)
	if err != nil {
		return IngestResult{}, err
	}

	if !found {
		feed, err = st.AddFeed(ctx, core.Feed{URL: req.Feed, Alias: req.Alias, Tags: req.Tags, Source: core.SourceLocal})
		if err != nil {
			return IngestResult{}, err
		}
	}
	newItems, err := a.recordDocument(ctx, st, feed.URL, items)
	if err != nil {
		return IngestResult{}, err
	}
	return IngestResult{
		Head:     OKHead(),
		FeedURL:  feed.URL,
		Created:  !found,
		Fetched:  len(items),
		NewItems: len(newItems),
		Deduped:  len(items) - len(newItems),
		Items:    newItems,
	}, nil
}

// ingestable reports why the resolved target cannot take a document, or nil.
func ingestable(req IngestRequest, feed core.Feed, found bool) error {
	switch {
	case found && feed.Source != core.SourceLocal:
		return usageErr("cannot ingest into " + feed.URL + ": it is a fetched feed, and only a local feed takes supplied documents")
	case found:
		return nil
	case !req.Create:
		return &core.FeedError{
			Category: core.CatUsage,
			Message:  "no such feed: " + req.Feed,
			Err:      core.ErrUsage,
			Remedy:   "pass --create to create it as a local feed",
		}
	case !isAbsoluteURI(req.Feed):
		return usageErr("a created feed needs an absolute URI as its identifier, such as urn:example:notes; got " + req.Feed)
	default:
		return nil
	}
}

// readDocument decodes and parses a whole feed document into items carrying their
// dedup keys.
func (a *App) readDocument(ctx context.Context, doc io.Reader, baseURL string) ([]core.Item, error) {
	raw, err := io.ReadAll(doc)
	if err != nil {
		return nil, fmt.Errorf("read feed document: %w", err)
	}
	body, _ := fetch.DecodeBody(raw, "")
	parsed, err := a.resolveParser().Parse(ctx, body, baseURL)
	if err != nil {
		// The parse error is flattened to text: it classifies as a feed-scoped
		// failure, which would hide the exit code of ErrDataInvalid.
		detail := err.Error()
		if fe, ok := errors.AsType[*core.FeedError](err); ok {
			detail = fe.Detail()
		}
		return nil, fmt.Errorf("%w: %s", core.ErrDataInvalid, detail)
	}
	for i := range parsed.Items {
		parsed.Items[i].DedupKey = parse.DedupKey(parsed.Items[i])
	}
	return parsed.Items, nil
}

// recordDocument stores the items and marks the feed as read now, returning the
// items not seen before. A local feed is never due, so its next-due time is moot.
func (a *App) recordDocument(ctx context.Context, st store.Store, feedURL string, items []core.Item) ([]core.Item, error) {
	newItems, err := st.UpsertItems(ctx, feedURL, items)
	if err != nil {
		return nil, fmt.Errorf("upsert items for %q: %w", feedURL, err)
	}
	now := a.clock()
	if _, err := st.RecordSuccess(ctx, feedURL, now, now, ""); err != nil {
		return nil, fmt.Errorf("record success for %q: %w", feedURL, err)
	}
	return newItems, nil
}
