package fetch

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"

	"github.com/andreswebs/feedwatch/core"
)

func TestIsTransientClassification(t *testing.T) {
	netCause := &net.OpError{Op: "read", Err: errors.New("connection reset by peer")}
	tests := []struct {
		name   string
		status int
		err    error
		want   bool
	}{
		{"5xx status", http.StatusBadGateway, nil, true},
		{"503 status", http.StatusServiceUnavailable, nil, true},
		{"429 status", http.StatusTooManyRequests, nil, true},
		{"404 status", http.StatusNotFound, nil, false},
		{"400 status", http.StatusBadRequest, nil, false},
		{"timeout error", 0, core.TimeoutErr("u", context.DeadlineExceeded), true},
		{"network transport error", 0, core.NetworkErr("u", netCause), true},
		{"ssrf block (no transport cause)", 0, &core.FeedError{Category: core.CatNetwork, Message: "blocked"}, false},
		{"parse error", 0, core.ParseErr("u", errors.New("bad xml")), false},
		{"non-feed error", 0, errors.New("boom"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isTransient(tt.status, tt.err); got != tt.want {
				t.Errorf("isTransient(%d, %v) = %v, want %v", tt.status, tt.err, got, tt.want)
			}
		})
	}
}
