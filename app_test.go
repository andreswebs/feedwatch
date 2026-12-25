package feedwatch_test

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/andreswebs/feedwatch"
	"github.com/andreswebs/feedwatch/core"
	"github.com/andreswebs/feedwatch/internal/testsupport"
)

// countingStore counts Close calls so a test can assert that an injected store
// stays the embedder's to close.
type countingStore struct {
	*testsupport.InMemoryStore
	closes int
}

func (s *countingStore) Close() error {
	s.closes++
	return nil
}

// TestNewReturnsUsableApp is the tracer: the documented default path takes a
// config and no options.
func TestNewReturnsUsableApp(t *testing.T) {
	app, err := feedwatch.New(feedwatch.Defaults())
	if err != nil {
		t.Fatalf("New(Defaults()) = %v, want nil", err)
	}
	if app == nil {
		t.Fatal("New(Defaults()) returned a nil App")
	}
	if err := app.Close(); err != nil {
		t.Errorf("Close() = %v, want nil", err)
	}
}

// TestNewRejectsInvalidConfig pins that New validates, so an unusable config
// fails at construction with a config-category error rather than at first use.
func TestNewRejectsInvalidConfig(t *testing.T) {
	app, err := feedwatch.New(feedwatch.Config{})
	if err == nil {
		t.Fatal("New(Config{}) = nil error, want a config error")
	}
	if !errors.Is(err, core.ErrConfig) {
		t.Errorf("errors.Is(err, core.ErrConfig) = false, want true; err = %v", err)
	}
	if app != nil {
		t.Errorf("New returned a non-nil App alongside an error")
	}
}

// TestNewPerformsNoIO pins the construction contract: New opens no store and
// creates no directory, so a use case that never touches the store (discover)
// leaves no database behind.
func TestNewPerformsNoIO(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_STATE_HOME", xdg)

	app, err := feedwatch.New(feedwatch.Defaults())
	if err != nil {
		t.Fatalf("New(Defaults()) = %v, want nil", err)
	}
	if err := app.Close(); err != nil {
		t.Fatalf("Close() = %v, want nil", err)
	}

	entries, err := os.ReadDir(xdg)
	if err != nil {
		t.Fatalf("read %q: %v", xdg, err)
	}
	if len(entries) != 0 {
		t.Errorf("New created %d entries under %q, want none", len(entries), xdg)
	}
	if _, err := os.Stat(filepath.Join(xdg, "feedwatch")); !os.IsNotExist(err) {
		t.Errorf("stat default store dir: %v, want not-exist", err)
	}
}

// TestCloseIsIdempotentAndSparesInjectedStore pins the ownership rule: Close
// releases only what the App opened, and repeating it is safe.
func TestCloseIsIdempotentAndSparesInjectedStore(t *testing.T) {
	injected := &countingStore{InMemoryStore: testsupport.NewInMemoryStore(core.SystemClock)}

	app, err := feedwatch.New(feedwatch.Defaults(), feedwatch.WithStore(injected))
	if err != nil {
		t.Fatalf("New = %v, want nil", err)
	}
	for i := range 2 {
		if err := app.Close(); err != nil {
			t.Fatalf("Close() call %d = %v, want nil", i+1, err)
		}
	}
	if injected.closes != 0 {
		t.Errorf("injected store Close called %d times, want 0", injected.closes)
	}
}

// TestAppSendsConfiguredHeaders pins that an embedding program sets request
// headers through Config alone, over the shipped fetcher.
func TestAppSendsConfiguredHeaders(t *testing.T) {
	srv := testsupport.NewFeedServer()
	t.Cleanup(srv.Close)
	srv.Register("/feed", testsupport.Endpoint{Body: `<rss version="2.0"><channel><title>Blog</title></channel></rss>`})
	target := srv.URL("/feed")
	u, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}

	cfg := feedwatch.Defaults()
	cfg.Headers = core.HeaderSet{
		Global: []core.Header{{Name: "X-Probe", Value: "g"}},
		Host: []core.HostHeader{
			{Host: u.Host, Header: core.Header{Name: "Authorization", Value: "Bearer t0ken"}},
			{Host: "other.example", Header: core.Header{Name: "X-Other", Value: "o"}},
		},
	}
	app, err := feedwatch.New(cfg, feedwatch.WithStore(testsupport.NewInMemoryStore(nil)))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	if _, err := app.Add(context.Background(), feedwatch.AddRequest{URL: target}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	got := srv.LastRequest("/feed")
	if got.Get("X-Probe") != "g" || got.Get("Authorization") != "Bearer t0ken" || got.Get("X-Other") != "" {
		t.Errorf("request headers = %v, want the global and this host's headers only", got)
	}
}

// TestAppUserAgent pins that an embedding program that leaves UserAgent empty
// identifies itself as feedwatch, and that a configured value is sent as given.
func TestAppUserAgent(t *testing.T) {
	for configured, want := range map[string]string{
		"":           feedwatch.DefaultUserAgent(),
		"custom/1.0": "custom/1.0",
		"feedwatch":  "feedwatch",
	} {
		t.Run(configured, func(t *testing.T) {
			srv := testsupport.NewFeedServer()
			t.Cleanup(srv.Close)
			srv.Register("/feed", testsupport.Endpoint{Body: `<rss version="2.0"><channel><title>Blog</title></channel></rss>`})

			cfg := feedwatch.Defaults()
			cfg.UserAgent = configured
			app, err := feedwatch.New(cfg, feedwatch.WithStore(testsupport.NewInMemoryStore(nil)))
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			t.Cleanup(func() { _ = app.Close() })
			if _, err := app.Add(context.Background(), feedwatch.AddRequest{URL: srv.URL("/feed")}); err != nil {
				t.Fatalf("Add: %v", err)
			}
			if got := srv.LastRequest("/feed").Get("User-Agent"); got != want {
				t.Errorf("User-Agent = %q, want %q", got, want)
			}
		})
	}
}
