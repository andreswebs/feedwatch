package store

import (
	"context"
	"time"

	"github.com/andreswebs/feedwatch/core"
)

// Store persists subscriptions and item history behind a backend-agnostic
// interface. Methods take a context for cancellation and deadlines only.
// Implementations are safe for concurrent use across distinct feeds, which
// never share rows. Feed references (ref) resolve either an exact URL or a
// unique alias.
type Store interface {
	// AddFeed upserts a subscription, returning the stored feed. Source is
	// written on insert, with "" meaning core.SourceHTTP, and never changed for an
	// existing feed.
	AddFeed(ctx context.Context, f core.Feed) (core.Feed, error)
	// RemoveFeed unsubscribes the feed identified by ref.
	RemoveFeed(ctx context.Context, ref string) error
	// GetFeed returns the feed identified by ref.
	GetFeed(ctx context.Context, ref string) (core.Feed, error)
	// ListFeeds returns the subscriptions matching the filter.
	ListFeeds(ctx context.Context, f core.ListFilter) ([]core.Feed, error)
	// DueFeeds returns active core.SourceHTTP feeds whose next-due time is at or
	// before now, narrowed by the filter's tags. The filter's Status and Source
	// are ignored: a due feed is active and fetched by definition.
	DueFeeds(ctx context.Context, now time.Time, f core.ListFilter) ([]core.Feed, error)
	// SetStatus enables or disables a feed.
	SetStatus(ctx context.Context, url string, s core.FeedStatus) error
	// SetTags replaces a feed's tag set with the canonical form of tags, writing
	// an empty set when tags is empty. Add, remove, and clear semantics are the
	// caller's to compute.
	SetTags(ctx context.Context, url string, tags []string) error
	// TagCounts returns each distinct tag with the number of subscriptions
	// carrying it, sorted by tag, counting feeds of any status.
	TagCounts(ctx context.Context) ([]core.TagCount, error)
	// SetValidators writes conditional-GET validators, skipping empty values.
	SetValidators(ctx context.Context, url, etag, lastModified string) error
	// RecordSuccess clears failure state, resets the consecutive rate-limit count
	// to zero, and schedules the next poll. When
	// finalURL is non-empty and differs from url, the feed is renamed to
	// finalURL (a permanent-redirect rewrite), cascading to its items, unless
	// finalURL is already subscribed, in which case the rewrite is skipped. It
	// returns renamedTo, the new canonical URL when a rename was applied, or ""
	// when the feed URL was unchanged (including a rename declined because the
	// target was already subscribed), so the caller reports what happened rather
	// than what was intended.
	RecordSuccess(ctx context.Context, url string, fetchedAt, nextDue time.Time, finalURL string) (renamedTo string, err error)
	// RecordFailure increments failure state and schedules a backed-off retry. It
	// leaves the rate-limit count alone.
	RecordFailure(ctx context.Context, url string, cat core.Category, msg string, at, nextDue time.Time) error
	// RecordRateLimited sets the last error, its time, and the next-due time, and
	// increments the consecutive rate-limit count, returning the new count. It
	// does not change the failure count or the status.
	RecordRateLimited(ctx context.Context, url, msg string, at, nextDue time.Time) (count int, err error)
	// Defer sets the next-due time and nothing else.
	Defer(ctx context.Context, url string, nextDue time.Time) error
	// UpsertItems inserts items, returning only those not seen before.
	UpsertItems(ctx context.Context, feedURL string, items []core.Item) (newItems []core.Item, err error)
	// QueryItems returns stored items matching the query, along with the count of
	// items excluded from a publication-axis date window for having a null
	// publication time.
	QueryItems(ctx context.Context, q core.ItemQuery) (core.ItemQueryResult, error)
	// PruneItems deletes item rows per the policy, preserving dedup state.
	PruneItems(ctx context.Context, p core.PrunePolicy) (deleted int, err error)
	// SchemaVersion reports the applied migration version.
	SchemaVersion(ctx context.Context) (int, error)
	// Pending reports how many migrations have not yet been applied.
	Pending(ctx context.Context) (int, error)
	// Migrate applies pending migrations, returning the count applied.
	Migrate(ctx context.Context) (applied int, err error)
	// Close releases the underlying resources.
	Close() error
}
