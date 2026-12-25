package poll

import (
	"net/url"
	"strings"
)

// siteOf returns the key that groups feeds believed to share one request budget:
// the host name without its port, in lowercase, less one leading "www." label.
// Other subdomains stay apart, since they are often separate services. The key
// is for grouping only and must never be written back to a feed. A URL without
// a host groups under its raw string.
func siteOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return rawURL
	}
	host := strings.ToLower(u.Hostname())
	if rest := strings.TrimPrefix(host, "www."); rest != "" {
		return rest
	}
	return host
}
