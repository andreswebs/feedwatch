package core

import "time"

// FeedStatus is the lifecycle state of a subscription.
type FeedStatus string

const (
	// FeedActive marks a feed that poll will fetch when due.
	FeedActive FeedStatus = "active"
	// FeedDisabled marks a feed that poll skips until re-enabled.
	FeedDisabled FeedStatus = "disabled"
)

// FeedSource is where a feed's documents come from. It is fixed when the feed is
// created.
type FeedSource string

const (
	// SourceHTTP marks a feed that poll and check request over HTTP.
	SourceHTTP FeedSource = "http"
	// SourceLocal marks a feed whose documents the caller supplies. Its URL is an
	// opaque identifier that is never requested.
	SourceLocal FeedSource = "local"
)

// Feed is a subscription. The URL is the canonical identity and dedup key.
type Feed struct {
	URL            string        // canonical identity
	Alias          string        // optional, unique when set
	Tags           []string      // user-assigned lane labels, canonical order
	Interval       time.Duration // 0 means use the configured default
	Status         FeedStatus
	ETag           string // conditional-GET validator
	LastModified   string // conditional-GET validator
	FailureCount   int
	LastError      string
	LastErrorAt    *time.Time
	LastFetchAt    *time.Time
	NextDueAt      *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
	Source         FeedSource // SourceHTTP unless created as a local feed
	RateLimitCount int        // consecutive rate-limit responses, ended by a success
}

// FeedRename records a feed URL changed by a permanent-redirect rewrite during
// a poll. Its JSON tags define the agent-facing shape in the poll envelope.
type FeedRename struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Enclosure is a media attachment advertised by a feed item.
type Enclosure struct {
	URL    string `json:"url"`
	Type   string `json:"type"`
	Length int64  `json:"length,omitempty"`
}

// Item is a normalized feed entry. Its JSON tags define the agent-facing shape.
type Item struct {
	FeedURL         string      `json:"feed_url"`
	DedupKey        string      `json:"-"`            // internal identity
	GUID            string      `json:"id,omitempty"` // raw guid / atom id
	Title           string      `json:"title"`
	Link            string      `json:"link"`
	Summary         string      `json:"summary,omitempty"`
	SummaryText     string      `json:"summary_text,omitempty"`
	ContentHTML     string      `json:"content_html,omitempty"`
	ContentText     string      `json:"content_text,omitempty"`
	ContentMIMEType string      `json:"content_mime_type,omitempty"`
	BaseURL         string      `json:"base_url,omitempty"`
	Author          string      `json:"author,omitempty"`
	Categories      []string    `json:"categories,omitempty"`
	Enclosures      []Enclosure `json:"enclosures,omitempty"`
	PublishedAt     *time.Time  `json:"published_at"` // null when unparseable
	UpdatedAt       *time.Time  `json:"updated_at,omitempty"`
	FetchedAt       time.Time   `json:"fetched_at"`
	Seen            bool        `json:"-"`
}

// ParsedFeed is the normalized result of parsing a feed body: the items mapped
// onto core types, the feed's title, and its declared TTL, when present.
type ParsedFeed struct {
	Title string        // feed title, empty when absent
	TTL   time.Duration // declared poll interval; 0 when absent
	Items []Item
}
