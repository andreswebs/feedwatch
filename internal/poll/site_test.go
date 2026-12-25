package poll

import (
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"testing/quick"
)

var quickConfig = &quick.Config{MaxCount: 200}

// hostName is a generated lowercase host name of two to four labels, the first
// of which is never "www".
type hostName string

func (hostName) Generate(r *rand.Rand, _ int) reflect.Value {
	const letters = "abcdefghijklmnopqrstuvwxyz0123456789"
	labels := make([]string, 2+r.Intn(3))
	for i := range labels {
		b := make([]byte, 1+r.Intn(8))
		for j := range b {
			b[j] = letters[r.Intn(len(letters))]
		}
		labels[i] = string(b)
	}
	if labels[0] == "www" {
		labels[0] = "web"
	}
	return reflect.ValueOf(hostName(strings.Join(labels, ".")))
}

// TestSiteKeyEquivalence checks the grouping key.
//
// **Feature: 004-improvements, Property 5: For all host names h, ports p, and
// paths, the URLs built from h, upper-cased h, www. + h, and h:p have the same
// site key; and for all pairs of host names that differ in a label other than one
// leading www., the site keys differ.**
func TestSiteKeyEquivalence(t *testing.T) {
	same := func(h hostName, port uint16, seg uint32) bool {
		host, file := string(h), fmt.Sprintf("/%x/feed.xml?q=%d", seg, seg)
		want := siteOf("https://" + host + file)
		for _, u := range []string{
			"http://" + host,
			"https://" + strings.ToUpper(host) + file,
			"https://www." + host + file,
			"https://WWW." + strings.ToUpper(host) + file,
			fmt.Sprintf("http://%s:%d%s", host, port, file),
		} {
			if got := siteOf(u); got != want {
				t.Logf("siteOf(%q) = %q, want %q", u, got, want)
				return false
			}
		}
		return true
	}
	if err := quick.Check(same, quickConfig); err != nil {
		t.Error(err)
	}

	differ := func(h hostName, pick uint8) bool {
		labels := strings.Split(string(h), ".")
		labels[int(pick)%len(labels)] += "x"
		other := strings.Join(labels, ".")
		return siteOf("https://"+string(h)) != siteOf("https://"+other) &&
			siteOf("https://"+string(h)) != siteOf("https://sub."+string(h))
	}
	if err := quick.Check(differ, quickConfig); err != nil {
		t.Error(err)
	}
}

func TestSiteOfDegenerateHosts(t *testing.T) {
	for in, want := range map[string]string{
		"http://www./feed":            "www.",
		"http://www.www.example.com/": "www.example.com",
		"http://[::1]:8080/feed":      "::1",
		"not a url":                   "not a url",
		"http://%zz":                  "http://%zz",
		"":                            "",
	} {
		if got := siteOf(in); got != want {
			t.Errorf("siteOf(%q) = %q, want %q", in, got, want)
		}
	}
}
