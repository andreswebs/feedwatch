package core_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"testing/quick"

	"github.com/andreswebs/feedwatch/core"
)

var quickConfig = &quick.Config{MaxCount: 200}

func randFrom(r *rand.Rand, alphabet string, minLen, maxLen int) string {
	b := make([]byte, minLen+r.Intn(maxLen-minLen+1))
	for i := range b {
		b[i] = alphabet[r.Intn(len(alphabet))]
	}
	return string(b)
}

func pick(r *rand.Rand, from []string) string { return from[r.Intn(len(from))] }

func randCase(r *rand.Rand, s string) string {
	b := []byte(strings.ToLower(s))
	for i := range b {
		if r.Intn(2) == 0 {
			b[i] = strings.ToUpper(string(b[i]))[0]
		}
	}
	return string(b)
}

const (
	alnum      = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	tokenChars = alnum + "!#$%&'*+-.^_`|~"
	valueChars = alnum + " \t,;:=\"'()[]{}<>/?@\\!#$%&*+-.^_`|~"
)

type headerCase struct{ core.Header }

func (headerCase) Generate(r *rand.Rand, _ int) reflect.Value {
	return reflect.ValueOf(headerCase{core.Header{
		Name:  http.CanonicalHeaderKey("X" + randFrom(r, tokenChars, 0, 20)),
		Value: core.Secret(strings.Trim(randFrom(r, valueChars, 0, 40), " \t")),
	}})
}

type hostCase string

func (hostCase) Generate(r *rand.Rand, _ int) reflect.Value {
	h := randFrom(r, "abcdefghijklmnopqrstuvwxyz0123456789", 1, 10) + ".example"
	if r.Intn(2) == 0 {
		h += fmt.Sprintf(":%d", 1+r.Intn(65535))
	}
	return reflect.ValueOf(hostCase(h))
}

// **Feature: 004-improvements, Property 10: For all valid Header and HostHeader
// values, parsing the output of Entry yields an equal value, and printing that
// result yields the same string.**
func TestPropertyHeaderEntriesRoundTrip(t *testing.T) {
	if err := quick.Check(func(c headerCase, host hostCase) bool {
		h, err := core.ParseHeader(c.Entry())
		if err != nil || h != c.Header || h.Entry() != c.Entry() {
			return false
		}
		want := core.HostHeader{Host: string(host), Header: c.Header}
		hh, err := core.ParseHostHeader(want.Entry())
		return err == nil && hh == want && hh.Entry() == want.Entry()
	}, quickConfig); err != nil {
		t.Error(err)
	}
}

func TestParseHeaderNormalizes(t *testing.T) {
	h, err := core.ParseHeader("x-api-key:\t a, b: c ")
	if err != nil {
		t.Fatal(err)
	}
	if h.Name != "X-Api-Key" || h.Value.Reveal() != "a, b: c" {
		t.Errorf("ParseHeader = %s / %q", h.Name, h.Value.Reveal())
	}

	hh, err := core.ParseHostHeader("Feeds.Example:8443=Cookie: a=b=c")
	if err != nil {
		t.Fatal(err)
	}
	if hh.Host != "feeds.example:8443" || hh.Name != "Cookie" || hh.Value.Reveal() != "a=b=c" {
		t.Errorf("ParseHostHeader = %s / %s / %q", hh.Host, hh.Name, hh.Value.Reveal())
	}
}

// scopedSets is a flag set and an environment set over a small universe of names
// and hosts, so that collisions at every scope are common.
type scopedSets struct {
	Flags, Env core.HeaderSet
	Host       string
}

var (
	scopedNames = []string{"X-A", "X-B", "User-Agent"}
	scopedHosts = []string{"example.com", "www.example.com", "a.example.com", "example.com:8443", "other.test"}
)

func (scopedSets) Generate(r *rand.Rand, _ int) reflect.Value {
	n := 0
	header := func() core.Header {
		n++
		return core.Header{Name: randCase(r, pick(r, scopedNames)), Value: core.Secret(fmt.Sprintf("v%d", n))}
	}
	set := func() core.HeaderSet {
		var hs core.HeaderSet
		for range r.Intn(4) {
			hs.Global = append(hs.Global, header())
		}
		for range r.Intn(6) {
			hs.Host = append(hs.Host, core.HostHeader{Host: pick(r, scopedHosts), Header: header()})
		}
		return hs
	}
	return reflect.ValueOf(scopedSets{Flags: set(), Env: set(), Host: randCase(r, pick(r, scopedHosts))})
}

// expect states the precedence rule directly: the last entry for the name in the
// first source that has one, host scope before global and flags before
// environment.
func (s scopedSets) expect(name string) (string, bool) {
	global := func(hs core.HeaderSet) (v string, ok bool) {
		for _, h := range hs.Global {
			if strings.EqualFold(h.Name, name) {
				v, ok = h.Value.Reveal(), true
			}
		}
		return v, ok
	}
	host := func(hs core.HeaderSet) (v string, ok bool) {
		for _, h := range hs.Host {
			if strings.EqualFold(h.Name, name) && h.Host == strings.ToLower(s.Host) {
				v, ok = h.Value.Reveal(), true
			}
		}
		return v, ok
	}
	for _, lookup := range []func() (string, bool){
		func() (string, bool) { return host(s.Flags) },
		func() (string, bool) { return host(s.Env) },
		func() (string, bool) { return global(s.Flags) },
		func() (string, bool) { return global(s.Env) },
	} {
		if v, ok := lookup(); ok {
			return v, true
		}
	}
	return "", false
}

// **Feature: 004-improvements, Property 11: For all flag and environment header
// sets and all request hosts h, MergeHeaders(flags, env).For(h) contains, for
// each name, the flag value over the environment value at the same scope and the
// value scoped to exactly h over the global value; it contains no value scoped to
// any host other than h, including a subdomain or a www. spelling of h; and a
// User-Agent entry is resolved by the same rule.**
func TestPropertyHeaderResolutionIsScopedAndOrdered(t *testing.T) {
	if err := quick.Check(func(s scopedSets) bool {
		want := http.Header{}
		for _, name := range scopedNames {
			if v, ok := s.expect(name); ok {
				want.Set(name, v)
			}
		}
		return reflect.DeepEqual(core.MergeHeaders(s.Flags, s.Env).For(s.Host), want)
	}, quickConfig); err != nil {
		t.Error(err)
	}
}

type caseVariant struct{ Managed, Credential string }

func (caseVariant) Generate(r *rand.Rand, _ int) reflect.Value {
	return reflect.ValueOf(caseVariant{
		Managed: randCase(r, pick(r, []string{
			"Host", "Content-Length", "Transfer-Encoding", "Connection", "Accept-Encoding", "If-None-Match", "If-Modified-Since",
		})),
		Credential: randCase(r, pick(r, []string{"Authorization", "Cookie", "Proxy-Authorization"})),
	})
}

// **Feature: 004-improvements, Property 12: For all letter-case variants of the
// forbidden names, and for all entries with an empty name, no colon, or a line
// break in the value, Validate returns an error; for all letter-case variants of
// the credential names it returns an error at global scope and none at host
// scope.**
func TestPropertyForbiddenHeaderNamesAreRejected(t *testing.T) {
	global := func(name, value string) error {
		return core.HeaderSet{Global: []core.Header{{Name: name, Value: core.Secret(value)}}}.Validate()
	}
	scoped := func(name, value string) error {
		return core.HeaderSet{Host: []core.HostHeader{{
			Host: "example.com", Header: core.Header{Name: name, Value: core.Secret(value)},
		}}}.Validate()
	}
	rejected := func(errs ...error) bool {
		for _, err := range errs {
			if !errors.Is(err, core.ErrUsage) {
				return false
			}
		}
		return true
	}
	if err := quick.Check(func(v caseVariant, h headerCase) bool {
		value := h.Value.Reveal()
		_, noColon := core.ParseHeader(strings.ReplaceAll(value, ":", ""))
		_, emptyName := core.ParseHeader(":" + value)
		_, lineBreak := core.ParseHeader(h.Name + ": a" + value + "\r\nX-Injected: 1")
		return rejected(global(v.Managed, value), scoped(v.Managed, value)) &&
			rejected(global(v.Credential, value)) && scoped(v.Credential, value) == nil &&
			rejected(noColon, emptyName, lineBreak) &&
			rejected(global("", value), global(h.Name, value+"\n"), scoped(h.Name, value+"\r")) &&
			global(h.Name, value) == nil && scoped(h.Name, value) == nil
	}, quickConfig); err != nil {
		t.Error(err)
	}
}

type secretText string

func (secretText) Generate(r *rand.Rand, _ int) reflect.Value {
	return reflect.ValueOf(secretText(randFrom(r, alnum, len("[redacted]")+1, 40)))
}

// **Feature: 004-improvements, Property 13: For all strings s, formatting
// core.Secret(s) with every fmt verb, through slog, and through encoding/json,
// alone or nested in a Config, produces output that does not contain s when s is
// longer than the redaction marker's shared substrings.**
func TestPropertySecretIsNeverRendered(t *testing.T) {
	// %p is absent: fmt handles it before any method, and go vet rejects it here.
	verbs := []string{
		"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "% x", "%d", "%b", "%o", "%O",
		"%c", "%U", "%t", "%e", "%g", "%f", "%20s", "%-5.2v", "%T", "%z",
	}
	if err := quick.Check(func(text secretText) bool {
		s := core.Secret(text)
		set := core.HeaderSet{
			Global: []core.Header{{Name: "X-A", Value: s}},
			Host:   []core.HostHeader{{Host: "example.com", Header: core.Header{Name: "Cookie", Value: s}}},
		}

		var out bytes.Buffer
		for _, operand := range []any{s, &s, set, &set, []core.Secret{s}, map[string]core.Secret{"k": s}} {
			for _, verb := range verbs {
				fmt.Fprintf(&out, verb, operand)
			}
			fmt.Fprint(&out, operand)
			fmt.Fprintln(&out, operand)
			b, err := json.Marshal(operand)
			if err != nil {
				return false
			}
			out.Write(b)
			opts := &slog.HandlerOptions{Level: slog.LevelDebug}
			for _, h := range []slog.Handler{slog.NewJSONHandler(&out, opts), slog.NewTextHandler(&out, opts)} {
				for _, level := range []slog.Level{slog.LevelDebug, slog.LevelInfo, slog.LevelError} {
					slog.New(h).Log(context.Background(), level, "m", "k", operand)
				}
			}
		}
		b, err := s.MarshalText()
		if err != nil {
			return false
		}
		out.Write(b)
		return !strings.Contains(out.String(), string(text)) && s.Reveal() == string(text)
	}, quickConfig); err != nil {
		t.Error(err)
	}
}

func TestHeaderErrorsNeverRepeatTheValue(t *testing.T) {
	const token = "dDBrZW4"
	parse := func(entry string) error { _, err := core.ParseHeader(entry); return err }
	parseHost := func(entry string) error { _, err := core.ParseHostHeader(entry); return err }
	validate := func(h core.HeaderSet) error { return h.Validate() }

	cases := []struct {
		name string
		err  error
		want []string
	}{
		{"global credential", validate(core.HeaderSet{Global: []core.Header{{Name: "Authorization", Value: "Bearer " + token}}}),
			[]string{"Authorization", "global", "--host-header"}},
		{"managed name at host scope", parseHost("example.com=Host: " + token), []string{"Host"}},
		{"managed name at host scope in a set", validate(core.HeaderSet{Host: []core.HostHeader{{
			Host: "example.com", Header: core.Header{Name: "Connection", Value: token}}}}),
			[]string{"Connection", "example.com"}},
		{"bare credential", parse("Bearer " + token), nil},
		{"credential as the name", parse("Bearer " + token + ": x"), nil},
		{"line break", parse("X-A: " + token + "\nX-B: 1"), []string{"X-A"}},
		{"host form without a host, padded value", parseHost("Authorization: Basic " + token + "="), nil},
		{"host form without a host or padding", parseHost("Authorization: Basic " + token), nil},
		{"host form, padded bare value", parseHost(token + "="), nil},
		{"URL as the host", parseHost("https://user:" + token + "@example.com/=X-A: 1"), nil},
		{"empty host", parseHost("=X-A: " + token), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !errors.Is(tc.err, core.ErrUsage) {
				t.Fatalf("err = %v, want a usage error", tc.err)
			}
			if strings.Contains(tc.err.Error(), token) {
				t.Errorf("error repeats the value: %v", tc.err)
			}
			for _, w := range tc.want {
				if !strings.Contains(tc.err.Error(), w) {
					t.Errorf("error %q does not mention %q", tc.err, w)
				}
			}
		})
	}
}
