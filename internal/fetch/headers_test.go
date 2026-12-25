package fetch_test

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/andreswebs/feedwatch/core"
	"github.com/andreswebs/feedwatch/internal/fetch"
)

const wantAccept = "application/atom+xml, application/rss+xml, application/feed+json, " +
	"application/json;q=0.9, application/xml;q=0.9, text/xml;q=0.9, */*;q=0.8"

// recorder is a server that keeps the headers of the last request it received.
type recorder struct {
	URL  string
	Host string // the URL authority a host-scoped header must name
	Got  http.Header
}

func newRecorder(t *testing.T, redirectTo string) *recorder {
	t.Helper()
	rec := &recorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.Got = maps.Clone(r.Header)
		if redirectTo != "" {
			http.Redirect(w, r, redirectTo, http.StatusFound)
			return
		}
		_, _ = w.Write([]byte("<rss>ok</rss>"))
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	rec.URL, rec.Host = srv.URL, u.Host
	return rec
}

func hostHeader(host, name, value string) core.HostHeader {
	return core.HostHeader{Host: host, Header: core.Header{Name: name, Value: core.Secret(value)}}
}

func fetchWith(t *testing.T, target string, hs core.HeaderSet, opts ...fetch.Option) {
	t.Helper()
	f, err := fetch.New(append([]fetch.Option{fetch.WithAllowPrivate(true), fetch.WithHeaders(hs)}, opts...)...)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := f.Fetch(context.Background(), core.FetchRequest{URL: target, ETag: `"v1"`}); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
}

func TestHeadersAreResolvedPerRedirectHop(t *testing.T) {
	b := newRecorder(t, "")
	a := newRecorder(t, b.URL)
	fetchWith(t, a.URL, core.HeaderSet{
		Global: []core.Header{{Name: "X-Probe", Value: "g"}},
		Host: []core.HostHeader{
			hostHeader(a.Host, "Authorization", "Bearer t0ken"),
			hostHeader(b.Host, "X-For-B", "b"),
		},
	})

	want := []struct {
		server     string
		got        http.Header
		probe      string
		auth, forB string
	}{
		{"origin", a.Got, "g", "Bearer t0ken", ""},
		{"redirect target", b.Got, "g", "", "b"},
	}
	for _, w := range want {
		if got := w.got.Get("X-Probe"); got != w.probe {
			t.Errorf("%s: X-Probe = %q, want %q", w.server, got, w.probe)
		}
		if got := w.got.Get("Authorization"); got != w.auth {
			t.Errorf("%s: Authorization = %q, want %q", w.server, got, w.auth)
		}
		if got := w.got.Get("X-For-B"); got != w.forB {
			t.Errorf("%s: X-For-B = %q, want %q", w.server, got, w.forB)
		}
		if got := w.got.Get("Accept"); got != wantAccept {
			t.Errorf("%s: Accept = %q, want %q", w.server, got, wantAccept)
		}
		for name, values := range w.got {
			if strings.Contains(strings.Join(values, " "), "t0ken") && w.server != "origin" {
				t.Errorf("%s received the origin's credential in %s", w.server, name)
			}
		}
	}
}

func TestHeadersOverrideAtTheirScope(t *testing.T) {
	cases := []struct {
		name       string
		set        func(a, b string) core.HeaderSet
		header     string
		onA, onB   string
		fetchAgent string
	}{
		{
			name: "host-scoped user agent",
			set: func(a, _ string) core.HeaderSet {
				return core.HeaderSet{Host: []core.HostHeader{hostHeader(a, "User-Agent", "custom")}}
			},
			header: "User-Agent", onA: "custom", onB: "configured",
		},
		{
			name: "global user agent",
			set: func(_, _ string) core.HeaderSet {
				return core.HeaderSet{Global: []core.Header{{Name: "User-Agent", Value: "custom"}}}
			},
			header: "User-Agent", onA: "custom", onB: "custom",
		},
		{
			name: "host value over global value",
			set: func(a, _ string) core.HeaderSet {
				return core.HeaderSet{
					Global: []core.Header{{Name: "X-Probe", Value: "g"}},
					Host:   []core.HostHeader{hostHeader(a, "X-Probe", "h")},
				}
			},
			header: "X-Probe", onA: "h", onB: "g",
		},
		{
			name: "global referer",
			set: func(_, _ string) core.HeaderSet {
				return core.HeaderSet{Global: []core.Header{{Name: "Referer", Value: "https://reader.example/"}}}
			},
			header: "Referer", onA: "https://reader.example/", onB: "https://reader.example/",
		},
		{
			name: "referer scoped to the redirect target",
			set: func(_, b string) core.HeaderSet {
				return core.HeaderSet{Host: []core.HostHeader{hostHeader(b, "Referer", "https://reader.example/")}}
			},
			header: "Referer", onA: "", onB: "https://reader.example/",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := newRecorder(t, "")
			a := newRecorder(t, b.URL)
			fetchWith(t, a.URL, tc.set(a.Host, b.Host), fetch.WithUserAgent("configured"))
			if got := a.Got.Get(tc.header); got != tc.onA {
				t.Errorf("origin: %s = %q, want %q", tc.header, got, tc.onA)
			}
			if got := b.Got.Get(tc.header); got != tc.onB {
				t.Errorf("redirect target: %s = %q, want %q", tc.header, got, tc.onB)
			}
		})
	}
}

func TestRedirectsCarryNoAutomaticReferer(t *testing.T) {
	const feedPath = "/feed?key=k3y"
	for _, allowPrivate := range []bool{false, true} {
		t.Run(fmt.Sprintf("allowPrivate=%v", allowPrivate), func(t *testing.T) {
			last := newRecorder(t, "")
			middle := newRecorder(t, last.URL)
			first := newRecorder(t, middle.URL+feedPath)
			fetchWith(t, first.URL+feedPath, core.HeaderSet{}, fetch.WithAllowPrivate(allowPrivate))
			for name, rec := range map[string]*recorder{"second hop": middle, "third hop": last} {
				if rec.Got == nil {
					t.Fatalf("%s: not requested", name)
				}
				if got, sent := rec.Got["Referer"]; sent {
					t.Errorf("%s: Referer = %q, want none", name, got)
				}
			}
		})
	}

	t.Run("same host", func(t *testing.T) {
		var target http.Header
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/feed" {
				http.Redirect(w, r, "/moved", http.StatusMovedPermanently)
				return
			}
			target = maps.Clone(r.Header)
		}))
		t.Cleanup(srv.Close)
		fetchWith(t, srv.URL+feedPath, core.HeaderSet{})
		if target == nil {
			t.Fatal("redirect target: not requested")
		}
		if got, sent := target["Referer"]; sent {
			t.Errorf("Referer = %q, want none", got)
		}
	})
}

func TestNoConfiguredHeadersSendsOnlyTheClientsOwn(t *testing.T) {
	a := newRecorder(t, "")
	fetchWith(t, a.URL, core.HeaderSet{}, fetch.WithUserAgent("configured"))
	want := http.Header{
		"Accept":          {wantAccept},
		"Accept-Encoding": {"gzip"},
		"If-None-Match":   {`"v1"`},
		"User-Agent":      {"configured"},
	}
	if !reflect.DeepEqual(a.Got, want) {
		t.Errorf("headers = %v, want %v", a.Got, want)
	}
}
