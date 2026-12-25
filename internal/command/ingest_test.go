package command

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/andreswebs/feedwatch"
	"github.com/andreswebs/feedwatch/core"
)

const ingestDoc = `<rss version="2.0"><channel><title>t</title>
<item><guid isPermaLink="false">1</guid><title>One</title><link>http://example.com/1</link></item>
<item><guid isPermaLink="false">2</guid><title>Two</title><link>http://example.com/2</link></item>
</channel></rss>`

// runIngest drives ingest with the production store and parser against db.
func runIngest(t *testing.T, db string, in io.Reader, args ...string) runResult {
	t.Helper()
	d := Deps{Clock: core.SystemClock, Version: "1.2.3", In: in}
	return drive(t, d, append([]string{"--db", db, "ingest"}, args...)...)
}

func writeDoc(t *testing.T, content string) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "doc.xml")
	if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return name
}

func TestIngestReadsStdinOrFile(t *testing.T) {
	for name, tt := range map[string]struct {
		in   io.Reader
		args []string
	}{
		"stdin": {strings.NewReader(ingestDoc), nil},
		"file":  {iotest.ErrReader(errors.New("stdin was read")), []string{"--file", writeDoc(t, ingestDoc)}},
	} {
		t.Run(name, func(t *testing.T) {
			res := runIngest(t, tempDB(t), tt.in, append([]string{"urn:x:1", "--create"}, tt.args...)...)
			if res.code != 0 || res.err != "" {
				t.Fatalf("code = %d, stderr = %s", res.code, res.err)
			}
			var got feedwatch.IngestResult
			if err := json.Unmarshal([]byte(res.out), &got); err != nil {
				t.Fatal(err)
			}
			if !got.Created || got.FeedURL != "urn:x:1" || got.Fetched != 2 || got.NewItems != 2 || got.Deduped != 0 || len(got.Items) != 2 {
				t.Errorf("envelope = %s", res.out)
			}
		})
	}
}

func TestIngestFieldsProjectTheItems(t *testing.T) {
	res := runIngest(t, tempDB(t), strings.NewReader(ingestDoc), "urn:x:1", "--create", "--fields", "title,link")
	if want := `"items":[{"feed_url":"urn:x:1","link":"http://example.com/1","title":"One"},`; res.code != 0 || !strings.Contains(res.out, want) {
		t.Errorf("code = %d, stdout = %s, want it to contain %s", res.code, res.out, want)
	}
}

func TestIngestFailures(t *testing.T) {
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = null.Close() })
	unread := iotest.ErrReader(errors.New("stdin was read"))

	for name, tt := range map[string]struct {
		in   io.Reader
		args []string
		code int
		want []string
	}{
		"missing file":        {unread, []string{"urn:x:1", "--create", "--file", filepath.Join(t.TempDir(), "absent.xml")}, 74, []string{`"code":"io_error"`, "absent.xml"}},
		"directory as a file": {unread, []string{"urn:x:1", "--create", "--file", t.TempDir()}, 74, []string{`"code":"io_error"`}},
		"failing stdin":       {unread, []string{"urn:x:1", "--create"}, 74, []string{`"code":"io_error"`}},
		"not a feed":          {strings.NewReader("<html><body>hi</body></html>"), []string{"urn:x:1", "--create"}, 65, []string{`"code":"invalid_feed_document"`}},
		"no feed argument":    {unread, nil, 64, []string{`"code":"usage_error"`}},
		"terminal or null":    {null, []string{"urn:x:1", "--create"}, 64, []string{`"code":"usage_error"`, "--file"}},
		"unknown feed":        {unread, []string{"urn:x:1"}, 64, []string{"--create"}},
	} {
		t.Run(name, func(t *testing.T) {
			res := runIngest(t, tempDB(t), tt.in, tt.args...)
			if res.code != tt.code || res.out != "" {
				t.Errorf("code = %d, stdout = %q, want %d and nothing", res.code, res.out, tt.code)
			}
			for _, w := range tt.want {
				if !strings.Contains(res.err, w) {
					t.Errorf("stderr %s lacks %s", res.err, w)
				}
			}
		})
	}
}

func TestIsTerminal(t *testing.T) {
	regular, err := os.Open(writeDoc(t, ingestDoc))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = regular.Close() })
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close(); _ = w.Close() })

	for name, in := range map[string]io.Reader{"file": regular, "pipe": r, "buffer": strings.NewReader("")} {
		if isTerminal(in) {
			t.Errorf("a %s is taken for a terminal", name)
		}
	}
}

func TestSchemaIngest(t *testing.T) {
	res := runCLI(t, "1.2.3", "feedwatch", "schema", "ingest")
	cs := decodeCommandSchema(t, res.out)
	if len(cs.Args) != 1 || cs.Args[0].Name != "feed" || len(cs.Flags) != 6 {
		t.Errorf("args = %+v, %d flags, want feed and 6", cs.Args, len(cs.Flags))
	}
	for _, code := range []string{"0", "64", "65", "69", "70", "74", "78"} {
		if cs.ExitCodes[code] == "" {
			t.Errorf("exit code %s is not declared", code)
		}
	}
	if len(cs.ExitCodes) != 7 {
		t.Errorf("exit codes = %v, want 7", cs.ExitCodes)
	}
	if out := parseSchema(t, cs.Output); len(out.Properties) != 8 {
		t.Errorf("output schema = %s, want the ingest envelope", cs.Output)
	}
}
