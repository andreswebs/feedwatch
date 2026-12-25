package core_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/andreswebs/feedwatch/core"
)

func TestRemediationHint(t *testing.T) {
	due := time.Date(2026, 1, 2, 5, 4, 5, 0, time.FixedZone("plus2", 2*60*60))
	const dueText = "2026-01-02T03:04:05Z"

	cases := []struct {
		name    string
		status  int
		due     *time.Time
		want    []string
		notWant []string
	}{
		{"unauthorized", 401, nil, []string{"--host-header", "FEEDWATCH_HOST_HEADERS"}, nil},
		{"forbidden", 403, nil, []string{"--user-agent", "--host-header"}, nil},
		{"rate limited with due time", 429, &due, []string{"--per-host-delay", dueText}, nil},
		{"rate limited without due time", 429, nil, []string{"--per-host-delay"}, []string{"next due"}},
		{"forbidden ignores due time", 403, &due, []string{"--user-agent"}, []string{dueText}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := core.RemediationHint(tc.status, tc.due)
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("RemediationHint(%d) = %q, want it to contain %q", tc.status, got, w)
				}
			}
			for _, w := range tc.notWant {
				if strings.Contains(got, w) {
					t.Errorf("RemediationHint(%d) = %q, want it not to contain %q", tc.status, got, w)
				}
			}
		})
	}

	for _, status := range []int{0, 200, 304, 400, 404, 410, 500, 503} {
		if got := core.RemediationHint(status, &due); got != "" {
			t.Errorf("RemediationHint(%d) = %q, want no hint", status, got)
		}
	}
}

func TestFeedErrorRemedyOverridesOnlyTheHint(t *testing.T) {
	plain := core.HTTPErr("https://blog.example/feed.xml", 403, nil)
	plain.Message = "forbidden"
	remedied := *plain
	remedied.Remedy = "try another client"

	if got, want := plain.Hint(), core.ErrHTTP.Hint(); got != want {
		t.Errorf("Hint() without a remedy = %q, want the class hint %q", got, want)
	}
	if got := remedied.Hint(); got != "try another client" {
		t.Errorf("Hint() = %q, want the remedy", got)
	}
	if remedied.Error() != plain.Error() {
		t.Errorf("Error() changed: %q, want %q", remedied.Error(), plain.Error())
	}
	if remedied.Detail() != plain.Detail() {
		t.Errorf("Detail() changed: %q, want %q", remedied.Detail(), plain.Detail())
	}
	if remedied.Code() != plain.Code() || remedied.ExitCode() != plain.ExitCode() {
		t.Errorf("Code/ExitCode changed: %s/%d", remedied.Code(), remedied.ExitCode())
	}
	if !reflect.DeepEqual(remedied.ErrorDetails(), plain.ErrorDetails()) {
		t.Errorf("ErrorDetails() changed: %+v", remedied.ErrorDetails())
	}
}
