---
id: fee-3mmh
status: closed
deps: []
links: []
created: 2026-12-24T21:43:14Z
type: task
priority: 1
assignee: Andre Silva
parent: fee-0jfd
tags: [core, improvements, implementation]
---
# core: HeaderSet and the redacting Secret type

Add the pure request-header model: a Secret type that never renders its value, Header and HostHeader entries with a parser and printer, validation of forbidden and credential names, exact-host resolution, and flag-over-environment merging.

## Design

Part of epic `fee-0jfd`. Pure `core` code with no dependency on other tickets.
Nothing applies the header set to a request until `fee-nkfh`, and nothing
fills it from the command line until `fee-qrsb`.

Spec: [docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md),
component "Header set", data model "Header entries", Properties 10 to 13, and
"Security Considerations". Requirements 8.1, 8.2, 8.4 to 8.6, 8.9 to 8.12 in
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md).

The model lives in `core` so the library `Config` can carry it (8.15). Header
values are credentials more often than not, so the value type itself refuses
to render.

## New file `core/headers.go`

```go
type Secret string // every formatting, logging, and JSON path yields "[redacted]"

func (s Secret) Reveal() string

type Header struct {
	Name  string // canonical MIME header form
	Value Secret
}

type HostHeader struct {
	Host string // lowercase, as it appears in a URL authority
	Header
}

type HeaderSet struct {
	Global []Header
	Host   []HostHeader
}

func ParseHeader(entry string) (Header, error)         // "Name: Value"
func ParseHostHeader(entry string) (HostHeader, error) // "host=Name: Value"
func (h Header) Entry() string                         // printer, reveals the value
func (h HostHeader) Entry() string

func (hs HeaderSet) Validate() error
func (hs HeaderSet) For(host string) http.Header
func MergeHeaders(flags, env HeaderSet) HeaderSet
```

Grammar:

```text
header-entry = name ":" OWS value OWS
host-entry   = host "=" header-entry
name         = 1*tchar                    ; RFC 9110 token
host         = 1*( any char except "=" )  ; split at the first "="
value        = *( VCHAR / SP / HTAB )     ; no CR or LF
```

## Rules

- `Validate` rejects, at either scope and without regard to case: `Host`,
  `Content-Length`, `Transfer-Encoding`, `Connection`, `If-None-Match`,
  `If-Modified-Since` (8.10). The last two protect the conditional-GET
  validators the fetch client sets itself.
- `Validate` rejects `Authorization`, `Cookie`, and `Proxy-Authorization` in
  `Global` only, and the error tells the caller to use the host-scoped form
  (8.9).
- An entry with no colon, an empty name, a name that is not a token, or a CR
  or LF in the value is rejected by the parser (8.10).
- A host-scoped entry needs a non-empty host with no scheme, path, or
  whitespace; the parser lowercases it (8.2).
- Every error wraps `core.ErrUsage` (exit 64). Every error message names the
  header name and its scope and **never** contains the value. For an entry too
  malformed to have a name, the message must not echo the entry either: it may
  be a bare credential.
- `MergeHeaders`: a flag entry replaces an environment entry with the same
  name at the same scope, compared case-insensitively; within the host scope
  only for the same host (8.4).
- `For(host)`: the global headers overlaid with the entries whose `Host`
  equals the lowercased `host` exactly, so a host-scoped value replaces a
  global one of the same name (8.5). No subdomain match, no `www.` folding
  (8.6). The comparison is against the URL authority as written, so an entry
  for `example.com` does not match `example.com:8443`.
- `User-Agent` is an ordinary entry here (8.11); precedence over the
  configured user agent is the transport's job.

## `Secret` must redact through every path

Implement `fmt.Formatter` (covers every verb, including `%d`, `%x`, and
`%#v`), `String`, `GoString`, `LogValue` (`slog.LogValuer`), `MarshalJSON`,
and `MarshalText`. `String` alone is not enough: `fmt.Sprintf("%d", s)` on a
string-kinded type prints `%!d(core.Secret=<the value>)` unless `Format` is
defined.

## TDD plan

Property tests use `testing/quick` with `quick.Config{MaxCount: 200}` and a doc
comment `**Feature: 004-improvements, Property N: <property text>**`.
Generators implement `quick.Generator` for token names and printable values.

1. **(tracer)** Property 10: for every valid `Header` and `HostHeader`,
   parsing `Entry()` yields an equal value and printing that yields the same
   string.
2. Property 11: `MergeHeaders(flags, env).For(h)` holds the flag value over the
   environment value at one scope, the host value over the global one, and
   nothing scoped to another host, a subdomain, or a `www.` spelling.
3. Property 12: every letter-case variant of a forbidden name is rejected at
   both scopes; every variant of a credential name is rejected globally and
   accepted when host-scoped; empty name, no colon, and a line break are
   rejected.
4. Property 13: for random strings `s`, no `fmt` verb, no `slog` handler at
   any level, and no `encoding/json` marshal of a `Secret(s)`, alone or nested
   in a struct with an exported field, contains `s`. Skip strings short enough
   to be a substring of `[redacted]`.
5. Example: a validation error for
   `Authorization: Bearer t0ken` at global scope mentions `Authorization` and
   `--host-header`, and does not contain `t0ken`.

## Gotchas

- `fmt` cannot call methods on a value reached through an **unexported**
  struct field, so `fmt.Sprintf("%+v", x)` on a struct that holds a
  `HeaderSet` in an unexported field prints the raw value. Exported fields are
  safe. Never format such a struct; the transport in `fee-nkfh` keeps its set
  in an unexported field and must not be printed.
- `Entry()` reveals the value by design (it is the inverse of the parser).
  Nothing outside tests and the round-trip property should call it.
- `core` importing `net/http` for `http.Header` is intended.

## Acceptance Criteria

- The types and functions above exist in `core`.
- Properties 10 to 13 each have one tagged `testing/quick` test running at
  least 100 iterations.
- No error produced by this file contains a header value.
- `Secret` redacts through `fmt` (every verb), `slog`, `encoding/json`, and
  `encoding.TextMarshaler`.
- No golden file changes in this ticket.
- `make build` is green.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T11:06:27Z**

Added `core/headers.go` (`Secret`, `Header`, `HostHeader`, `HeaderSet`, `ParseHeader`, `ParseHostHeader`, `Validate`, `For`, `MergeHeaders`) with Properties 10 to 13 and an example table asserting that no error repeats a value. The usage-error helper in `core/tags.go` is renamed `usageErr` and shared.

For the next person: a duplicate name inside one source resolves to its last entry. `Secret` cannot redact `%p` (go vet rejects it) or a `encoding/json` map key; both are documented on the type and in the learnings. Non-ASCII value bytes are accepted, wider than the grammar's `VCHAR`.
