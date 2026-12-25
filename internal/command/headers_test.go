package command

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/andreswebs/feedwatch/core"
)

// headerProbe is a feed server that records the headers of its last request.
type headerProbe struct {
	*httptest.Server
	mu   sync.Mutex
	last http.Header
}

func newHeaderProbe(t *testing.T) *headerProbe {
	t.Helper()
	p := &headerProbe{}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.last = r.Header.Clone()
		p.mu.Unlock()
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(`<rss version="2.0"><channel><title>t</title><item><guid>1</guid><title>i</title></item></channel></rss>`))
	}))
	t.Cleanup(p.Close)
	return p
}

func (p *headerProbe) header(name string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.last.Values(name)
}

func (p *headerProbe) host() string { return strings.TrimPrefix(p.URL, "http://") }

// realCLI drives the production fetcher and store against a temporary file.
func realCLI(t *testing.T, args ...string) runResult {
	t.Helper()
	t.Setenv("FEEDWATCH_DB", filepath.Join(t.TempDir(), "feedwatch.db"))
	return drive(t, Deps{Clock: core.SystemClock, Version: "1.2.3"}, args...)
}

func TestHeaderFlagReachesServer(t *testing.T) {
	const entry = "Accept-Language: en, pt"
	for name, args := range map[string]func(url string) []string{
		"before the subcommand": func(url string) []string { return []string{"--header", entry, "add", "--tag", "a,b", url} },
		"after the subcommand":  func(url string) []string { return []string{"add", "--tag", "a,b", "--header", entry, url} },
		"joined":                func(url string) []string { return []string{"add", "--tag", "a,b", "--header=" + entry, url} },
	} {
		t.Run(name, func(t *testing.T) {
			p := newHeaderProbe(t)
			res := realCLI(t, args(p.URL)...)
			if res.code != 0 {
				t.Fatalf("code = %d, stderr = %s", res.code, res.err)
			}
			if got := p.header("Accept-Language"); !slices.Equal(got, []string{"en, pt"}) {
				t.Errorf("Accept-Language = %q, want one header with the comma kept", got)
			}
			if !strings.Contains(res.out, `"tags":["a","b"]`) {
				t.Errorf("--tag a,b did not yield two tags beside a header flag: %s", res.out)
			}
		})
	}
}

func TestHeaderEnvironment(t *testing.T) {
	p := newHeaderProbe(t)
	t.Setenv("FEEDWATCH_HEADERS", "X-One: env\r\n\n  \nX-Two: env\nX-Scoped: global\n")
	t.Setenv("FEEDWATCH_HOST_HEADERS", p.host()+"=X-Scoped: host\nother.example=X-Other: leak")

	res := realCLI(t, "--header", "x-one: flag", "--header", "X-Three: flag", "add", p.URL)
	if res.code != 0 {
		t.Fatalf("code = %d, stderr = %s", res.code, res.err)
	}
	for name, want := range map[string][]string{
		"X-One":    {"flag"},
		"X-Two":    {"env"},
		"X-Three":  {"flag"},
		"X-Scoped": {"host"},
		"X-Other":  nil,
	} {
		if got := p.header(name); !slices.Equal(got, want) {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

// TestHeaderEnvironmentWindowsLineEnding checks the CR is dropped before
// parsing, where it would be refused as a control character.
func TestHeaderEnvironmentWindowsLineEnding(t *testing.T) {
	t.Setenv("FEEDWATCH_HEADERS", "X-One: a\r\nX-Two: b\r\n")
	if got := resolvedConfig(t).Headers.Global; len(got) != 2 || got[0].Value.Reveal() != "a" {
		t.Errorf("global headers = %d entries, want X-One and X-Two without the CR", len(got))
	}
}

func TestRejectedHeaders(t *testing.T) {
	const secret = "s3cret"
	tests := map[string]struct {
		args []string
		env  map[string]string
		want []string
	}{
		"global credential": {
			args: []string{"--header", "Authorization: Bearer " + secret},
			want: []string{"Authorization", "--host-header"},
		},
		"global credential from the environment": {
			env:  map[string]string{"FEEDWATCH_HEADERS": "Cookie: " + secret},
			want: []string{"Cookie", "--host-header"},
		},
		"no colon": {
			args: []string{"--header", "X-Ok: 1", "--header", "no colon " + secret},
			want: []string{"entry 2 of --header"},
		},
		"empty name": {
			args: []string{"--header", ": " + secret},
			want: []string{"entry 1 of --header"},
		},
		"managed name": {
			args: []string{"--header", "Host: " + secret},
			want: []string{"Host", "entry 1 of --header"},
		},
		"managed name for one host": {
			args: []string{"--host-header", "a.example=accept-encoding: " + secret},
			want: []string{"Accept-Encoding", "entry 1 of --host-header"},
		},
		"managed name from the environment": {
			env:  map[string]string{"FEEDWATCH_HEADERS": "Accept-Encoding: " + secret},
			want: []string{"Accept-Encoding", "entry 1 of FEEDWATCH_HEADERS"},
		},
		"control character": {
			args: []string{"--header", "X-Token: " + secret + "\r\nX-Injected: 1"},
			want: []string{"X-Token", "entry 1 of --header"},
		},
		"host entry without a host": {
			args: []string{"--host-header", "Authorization: " + secret},
			want: []string{"entry 1 of --host-header"},
		},
		"environment entry": {
			env:  map[string]string{"FEEDWATCH_HOST_HEADERS": "a.example=X-Ok: 1\nb.example=" + secret},
			want: []string{"entry 2 of FEEDWATCH_HOST_HEADERS"},
		},
		"control character from the environment": {
			env:  map[string]string{"FEEDWATCH_HEADERS": "X-Token: " + secret + "\rX-Injected: 1"},
			want: []string{"X-Token", "entry 1 of FEEDWATCH_HEADERS"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			p := newHeaderProbe(t)
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			res := realCLI(t, append(tt.args, "add", p.URL)...)
			if res.code != 64 {
				t.Errorf("code = %d, want 64", res.code)
			}
			for _, w := range tt.want {
				if !strings.Contains(res.err, w) {
					t.Errorf("stderr lacks %q: %s", w, res.err)
				}
			}
			if strings.Contains(res.out+res.err, secret) {
				t.Errorf("the entry leaked: %s%s", res.out, res.err)
			}
			if p.last != nil {
				t.Error("a request was sent")
			}
		})
	}
}

// TestHeaderValuesAreNeverPrinted covers the surfaces that describe flags and
// the most talkative log level.
func TestHeaderValuesAreNeverPrinted(t *testing.T) {
	const secret = "s3cret"
	p := newHeaderProbe(t)
	t.Setenv("FEEDWATCH_HEADERS", "X-Env: env-"+secret)
	db := filepath.Join(t.TempDir(), "feedwatch.db")
	flags := []string{"--db", db, "--log-level", "debug", "--header", "X-Token: " + secret, "--host-header", p.host() + "=Authorization: Bearer " + secret}

	for _, args := range [][]string{
		{"--help"}, {"schema"}, {"poll", "--help"}, {"add", p.URL}, {"poll", "--force"}, {"check"}, {"list"}, {"bogus"}, {"list", "--bogus"},
	} {
		res := realCLI(t, append(slices.Clone(flags), args...)...)
		if strings.Contains(res.out+res.err, secret) {
			t.Errorf("%v printed a header value: %s%s", args, res.out, res.err)
		}
		if args[0] == "poll" && args[1] == "--force" && !strings.Contains(res.out, p.URL) {
			t.Errorf("poll did not reach the feed: %s%s", res.out, res.err)
		}
	}
	if got := p.header("Authorization"); !slices.Equal(got, []string{"Bearer " + secret}) {
		t.Errorf("Authorization = %q; the credential must have been in use for this test to mean anything", got)
	}
}
