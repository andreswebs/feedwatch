package parse

import (
	"bytes"
	"context"
	"time"

	"github.com/andreswebs/feedwatch/core"
	"github.com/mmcdole/gofeed/v2"
)

// GofeedParser implements Parser over github.com/mmcdole/gofeed, which
// auto-detects RSS 0.9x/1.0/2.0, Atom 1.0, and JSON Feed from a single parser,
// tolerates malformed XML, and resolves CDATA and entities. It performs raw
// field mapping only; date normalization, field precedence, base-URL
// resolution, and the dedup key are applied by later layers.
//
// GofeedParser is safe for concurrent use, which the poll worker pool relies on:
// it parses feeds in parallel.
type GofeedParser struct{}

// feedParser leaves the document size unlimited: the body is already in memory
// when it gets here, so a limit would only reject large feeds.
var feedParser = gofeed.NewParser(gofeed.WithMaxDocumentSize(-1))

// Compile-time conformance: GofeedParser satisfies Parser.
var _ Parser = (*GofeedParser)(nil)

// New returns a GofeedParser ready to parse any supported feed format.
func New() *GofeedParser {
	return &GofeedParser{}
}

// Parse decodes a feed body into a core.ParsedFeed. A failure to parse returns a
// parse-category *core.FeedError scoped to baseURL.
func (p *GofeedParser) Parse(_ context.Context, body []byte, baseURL string) (core.ParsedFeed, error) {
	feed, err := feedParser.Parse(bytes.NewReader(body), gofeed.WithKeepSource())
	if err != nil {
		return core.ParsedFeed{}, core.ParseErr(baseURL, err)
	}

	feedBase := feed.Link
	feedAuthor := feedAuthorName(feed)

	pf := core.ParsedFeed{
		Title: feed.Title,
		TTL:   extractTTL(feed),
		Items: make([]core.Item, 0, len(feed.Items)),
	}
	rdf := isRDF(feed, body)
	for i := range feed.Items {
		restoreV1Semantics(feed, i, rdf)
		// The universal gofeed model drops an entry's xml:base and content
		// MIME type, so RawItem leaves them empty on this path; Normalize then
		// resolves the base URL from the item link, feed link, or feed URL.
		pf.Items = append(pf.Items, Normalize(RawItem{Item: &feed.Items[i]}, feedBase, baseURL, feedAuthor))
	}
	return pf, nil
}

// restoreV1Semantics keeps two item fields as gofeed v1 reported them, because
// stored items and queries depend on them.
//
// An Atom entry without a published date takes its updated date. Many Atom feeds
// carry only updated, and their items would otherwise have no publication time.
//
// An RSS 1.0 or 0.9 item takes no ID from its rdf:about. Such items are stored
// under their link, and a new ID that differs from the link would make every one
// of them reappear as new. A <guid> element is kept.
func restoreV1Semantics(feed *gofeed.Feed, i int, rdf bool) {
	it := &feed.Items[i]
	if feed.Format == gofeed.FormatAtom && it.PublishedRaw == "" {
		it.Published = it.Updated
	}
	if rf, ok := feed.RSS(); ok && rdf && !rf.Items[i].GUID.IsPermaLink {
		it.ID = ""
	}
}

// isRDF reports whether the feed is an RDF document (RSS 1.0 or 0.9). The version
// alone does not tell: an <rss> element may carry either number.
func isRDF(feed *gofeed.Feed, body []byte) bool {
	return feed.Format == gofeed.FormatRSS &&
		(feed.Version == "1.0" || feed.Version == "0.9") &&
		bytes.Contains(body, []byte("http://www.w3.org/1999/02/22-rdf-syntax-ns#"))
}

// feedAuthorName returns the feed-level author (RSS managingEditor, or the Atom
// feed author, which gofeed unifies onto Authors), the middle tier of the item
// author cascade.
func feedAuthorName(feed *gofeed.Feed) string {
	if len(feed.Authors) > 0 {
		return feed.Authors[0].Name
	}
	return ""
}

// extractTTL recovers the RSS <ttl> (in minutes) that the universal gofeed
// model discards. It is meaningful only for RSS; Atom and JSON Feed have no
// equivalent, so they yield 0.
func extractTTL(feed *gofeed.Feed) time.Duration {
	rf, ok := feed.RSS()
	if !ok || rf.TTL <= 0 {
		return 0
	}
	return time.Duration(rf.TTL) * time.Minute
}
