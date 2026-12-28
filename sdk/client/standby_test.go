package client

import (
	"context"
	"fastcat.local/platform/api"
	"github.com/quic-go/quic-go"
	"testing"
	"time"
)

func TestStandbyBoundaries(t *testing.T) {
	now := time.Now()
	primary := &link{Selection: &Selection{Line: api.Line{ID: "line", Address: "a", ServerName: "s"}, renew: now.Add(time.Minute)}}
	copy := *primary.Selection
	extra := &link{Selection: &copy}
	idle := &quic.IdleTimeoutError{}
	if !eligibleStandby(primary, extra, idle, now) || eligibleStandby(primary, extra, context.Canceled, now) || eligibleStandby(primary, extra, idle, now.Add(time.Minute)) {
		t.Fatal("timeout/expiry")
	}
	extra.Line.Address = "b"
	if eligibleStandby(primary, extra, idle, now) {
		t.Fatal("different endpoint")
	}
	extra.Line = primary.Line
	primary.renew = time.Time{}
	if eligibleStandby(primary, extra, idle, now) {
		t.Fatal("withdrawn")
	}
}
