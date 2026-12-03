package sqlite

import (
	"context"
	"testing"
	"time"

	"github.com/andreswebs/feedwatch/core"
)

// TestPruneBlanksSummaryText checks both prune statements clear every content
// column of a tombstoned row, summary_text included. Tombstoned rows are never
// returned by a query, so the stored row is read directly.
func TestPruneBlanksSummaryText(t *testing.T) {
	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	cutoff := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		policy core.PrunePolicy
	}{
		{name: "by age", policy: core.PrunePolicy{KeepBefore: &cutoff}},
		{name: "by max per feed", policy: core.PrunePolicy{MaxPerFeed: 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := openTestStore(t)
			ctx := context.Background()
			if _, err := s.Migrate(ctx); err != nil {
				t.Fatalf("Migrate: %v", err)
			}
			const url = "https://blog.example/feed.xml"
			if _, err := s.AddFeed(ctx, core.Feed{URL: url, Status: core.FeedActive}); err != nil {
				t.Fatalf("AddFeed: %v", err)
			}
			recent := migrateTestNow()
			if _, err := s.UpsertItems(ctx, url, []core.Item{
				{FeedURL: url, DedupKey: "old", Summary: "<p>s</p>", SummaryText: "s",
					ContentHTML: "<p>c</p>", ContentText: "c", PublishedAt: &old, FetchedAt: old},
				{FeedURL: url, DedupKey: "recent", PublishedAt: &recent, FetchedAt: recent},
			}); err != nil {
				t.Fatalf("UpsertItems: %v", err)
			}

			if n, err := s.PruneItems(ctx, tt.policy); err != nil || n != 1 {
				t.Fatalf("PruneItems = %d, %v; want 1 tombstoned", n, err)
			}

			var summary, summaryText, contentHTML, contentText string
			if err := s.db.QueryRowContext(ctx,
				`SELECT summary, summary_text, content_html, content_text FROM items
				 WHERE feed_url = ? AND dedup_key = 'old' AND tombstoned = 1`, url,
			).Scan(&summary, &summaryText, &contentHTML, &contentText); err != nil {
				t.Fatalf("read tombstoned row: %v", err)
			}
			if summary != "" || summaryText != "" || contentHTML != "" || contentText != "" {
				t.Errorf("tombstoned content not blanked: summary=%q summary_text=%q content_html=%q content_text=%q",
					summary, summaryText, contentHTML, contentText)
			}
		})
	}
}
