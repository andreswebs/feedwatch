package core

import (
	"net/http"
	"time"
)

// RemediationHint returns the setting to change after a fetch failed with the
// given HTTP status, or "" when the status has no specific remedy. nextDue is
// when the feed is next due, stated for a rate limit when known. For a rate-limited
// 403 (see FeedError.RateLimited), pass http.StatusTooManyRequests. The text is
// built from these two arguments alone, so it cannot carry response content or
// a configured header value.
func RemediationHint(status int, nextDue *time.Time) string {
	switch status {
	case http.StatusUnauthorized:
		return "the feed requires credentials; set them with --host-header or FEEDWATCH_HOST_HEADERS"
	case http.StatusForbidden:
		return "the host may be rejecting this client; identify it with --user-agent, or send the header it expects with --host-header"
	case http.StatusTooManyRequests:
		hint := "the host is rate limiting requests; "
		if nextDue != nil {
			hint += "the feed is next due at " + nextDue.UTC().Format(time.RFC3339) + "; "
		}
		return hint + "raise --per-host-delay to space requests to one host further apart"
	default:
		return ""
	}
}
