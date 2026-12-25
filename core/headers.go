package core

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
)

const redacted = "[redacted]"

// Secret is a string that never renders its content: every formatting, logging,
// and marshaling path yields "[redacted]". Only Reveal returns the value.
//
// Two paths read a string kind before consulting its methods and cannot be
// closed here: the %p verb, which go vet rejects, and a Secret used as the key
// of a map given to encoding/json, so a Secret must never be a map key.
type Secret string

// Reveal returns the protected value.
func (s Secret) Reveal() string { return string(s) }

// Format implements fmt.Formatter. String and GoString alone would not cover a
// verb such as %d, whose bad-verb output prints the raw operand.
func (s Secret) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, redacted) }

// String implements fmt.Stringer.
func (s Secret) String() string { return redacted }

// GoString implements fmt.GoStringer.
func (s Secret) GoString() string { return redacted }

// LogValue implements slog.LogValuer.
func (s Secret) LogValue() slog.Value { return slog.StringValue(redacted) }

// MarshalJSON implements json.Marshaler.
func (s Secret) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }

// MarshalText implements encoding.TextMarshaler.
func (s Secret) MarshalText() ([]byte, error) { return []byte(redacted), nil }

// Header is one configured request header.
type Header struct {
	Name  string // canonical MIME header form
	Value Secret
}

// HostHeader is a request header sent to one host only.
type HostHeader struct {
	Host string // lowercase, as it appears in a URL authority, port included
	Header
}

// HeaderSet is the configured request headers. Global headers go to every host;
// a Host entry goes only to its own host, where it replaces a global header of
// the same name.
type HeaderSet struct {
	Global []Header
	Host   []HostHeader
}

// managedHeaders are the names the HTTP client or the conditional-GET logic owns,
// so no configuration may set them at any scope.
var managedHeaders = []string{
	"Host",
	"Content-Length",
	"Transfer-Encoding",
	"Connection",
	"Accept-Encoding",
	"If-None-Match",
	"If-Modified-Since",
}

// credentialHeaders are the names whose values must be scoped to one host.
var credentialHeaders = []string{"Authorization", "Cookie", "Proxy-Authorization"}

// ParseHeader parses a "Name: Value" entry. A failure is a usage error that
// never repeats the entry, which may be a bare credential.
func ParseHeader(entry string) (Header, error) {
	name, value, ok := strings.Cut(entry, ":")
	if !ok {
		return Header{}, usageErr(`header entry has no colon, want "Name: Value"`)
	}
	h := Header{
		Name:  http.CanonicalHeaderKey(name),
		Value: Secret(strings.Trim(value, " \t")),
	}
	if err := h.validate("header"); err != nil {
		return Header{}, err
	}
	return h, nil
}

// ParseHostHeader parses a "host=Name: Value" entry, splitting at the first "=".
// A failure is a usage error that never repeats the entry, not even the part
// read as the host: an entry missing its host splits inside its own value.
func ParseHostHeader(entry string) (HostHeader, error) {
	host, rest, ok := strings.Cut(entry, "=")
	if !ok {
		return HostHeader{}, usageErr(`host header entry has no host, want "host=Name: Value"`)
	}
	if err := validateHeaderHost(host); err != nil {
		return HostHeader{}, err
	}
	h, err := ParseHeader(rest)
	if err != nil {
		return HostHeader{}, err
	}
	return HostHeader{Host: strings.ToLower(host), Header: h}, nil
}

// Entry prints the header in the form ParseHeader accepts. It reveals the value.
func (h Header) Entry() string { return h.Name + ": " + h.Value.Reveal() }

// Entry prints the header in the form ParseHostHeader accepts. It reveals the
// value.
func (h HostHeader) Entry() string { return h.Host + "=" + h.Header.Entry() }

// Validate reports whether every entry may be sent: well formed, not a header
// feedwatch manages itself, and, for a credential, scoped to a host. A failure
// is a usage error naming the header and its scope, never the value.
func (hs HeaderSet) Validate() error {
	for _, h := range hs.Global {
		if err := h.validate("global header"); err != nil {
			return err
		}
		if containsFold(credentialHeaders, h.Name) {
			return usageErr(fmt.Sprintf(
				"global header %q carries a credential and would be sent to every host; scope it to one host with --host-header",
				h.Name))
		}
	}
	for _, h := range hs.Host {
		if err := validateHeaderHost(h.Host); err != nil {
			return err
		}
		if err := h.validate(fmt.Sprintf("header for host %q:", h.Host)); err != nil {
			return err
		}
	}
	return nil
}

// For resolves the headers to send to a host, given as the authority of the
// request URL. The host is matched exactly apart from letter case.
func (hs HeaderSet) For(host string) http.Header {
	out := http.Header{}
	for _, h := range hs.Global {
		out.Set(h.Name, h.Value.Reveal())
	}
	for _, h := range hs.Host {
		if strings.EqualFold(h.Host, host) {
			out.Set(h.Name, h.Value.Reveal())
		}
	}
	return out
}

// MergeHeaders combines the entries given as flags with those from the
// environment. A flag entry replaces an environment entry of the same name at
// the same scope, and within the host scope only for the same host.
func MergeHeaders(flags, env HeaderSet) HeaderSet {
	var out HeaderSet
	for _, e := range env.Global {
		if !slices.ContainsFunc(flags.Global, func(f Header) bool {
			return strings.EqualFold(f.Name, e.Name)
		}) {
			out.Global = append(out.Global, e)
		}
	}
	for _, e := range env.Host {
		if !slices.ContainsFunc(flags.Host, func(f HostHeader) bool {
			return strings.EqualFold(f.Name, e.Name) && strings.EqualFold(f.Host, e.Host)
		}) {
			out.Host = append(out.Host, e)
		}
	}
	out.Global = append(out.Global, flags.Global...)
	out.Host = append(out.Host, flags.Host...)
	return out
}

// validate checks the rules that hold at every scope. scope introduces the
// header in the error message.
func (h Header) validate(scope string) error {
	if h.Name == "" {
		return usageErr("header entry has an empty name")
	}
	if strings.ContainsFunc(h.Name, func(r rune) bool { return !isTokenChar(r) }) {
		return usageErr("header entry has an invalid name; a name is letters, digits, and hyphens with no spaces")
	}
	if containsFold(managedHeaders, h.Name) {
		return usageErr(fmt.Sprintf("%s %q is managed by feedwatch and cannot be set", scope, h.Name))
	}
	if strings.ContainsFunc(h.Value.Reveal(), isForbiddenValueChar) {
		return usageErr(fmt.Sprintf("%s %q has a line break or control character in its value", scope, h.Name))
	}
	return nil
}

func validateHeaderHost(host string) error {
	if host == "" {
		return usageErr(`host header entry has an empty host, want "host=Name: Value"`)
	}
	if strings.ContainsFunc(host, func(r rune) bool {
		return r <= ' ' || r == 0x7f || strings.ContainsRune("=/?#@", r)
	}) {
		return usageErr("host header entry has an invalid host; give the bare host, with a port if the feed URL has one, and no scheme or path")
	}
	return nil
}

// isTokenChar reports whether r may appear in an RFC 9110 token.
func isTokenChar(r rune) bool {
	switch {
	case r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
		return true
	default:
		return strings.ContainsRune("!#$%&'*+-.^_`|~", r)
	}
}

// isForbiddenValueChar reports whether r is a control character other than a
// tab, which covers the CR and LF that would split a header.
func isForbiddenValueChar(r rune) bool {
	return (r < ' ' && r != '\t') || r == 0x7f
}

func containsFold(names []string, name string) bool {
	return slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, name) })
}
