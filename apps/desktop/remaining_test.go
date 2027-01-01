package main

import (
	"strings"
	"testing"
	"time"
)

func TestUsageMeter(t *testing.T) {
	for _, tt := range [][4]int64{{100, 0, 100, 0}, {80, 20, 60, 25}, {10, 12, 0, 100}, {0, 5, 0, 0}, {10, -1, 10, 0}, {1000, 1, 999, 0}, {1000, 899, 101, 89}} {
		left, pct := usageMeter(tt[0], tt[1])
		if left != tt[2] || int64(pct) != tt[3] {
			t.Errorf("quota and usage %v: got %d, %d%%", tt[:2], left, pct)
		}
	}
}

func TestPlanSummary(t *testing.T) {
	a := app{}
	now := time.Now()
	x := &a.overview.Account
	x.Quota, x.Used = 900, 540
	x.Expires = now.AddDate(0, 1, 0).Unix()
	x.ResetAt = x.Expires
	a.overview.Summary.Active = true
	for _, account := range []bool{false, true} {
		var p page
		a.planCard(&p, account)
		meters := 0
		for _, r := range p.rows {
			if r.kind == "progress" {
				meters++
				if r.text != tr("已用流量") || r.detail != "60" {
					t.Fatalf("wrong plan meter: %+v", r)
				}
			}
		}
		if meters != 1 {
			t.Fatalf("meters=%d", meters)
		}
	}
	if resetCaption(now, x.ResetAt, x.Expires) != "" || resetCaption(now, now.Unix(), x.Expires) != "" {
		t.Fatal("out of cycle reset")
	}
}

func TestResetCaptionUsesLocalDay(t *testing.T) {
	z := time.FixedZone("local", 8*60*60)
	now := time.Date(2026, 12, 30, 23, 50, 0, 0, z)
	expires := now.AddDate(0, 0, 4).Unix()
	if got := resetCaption(now, now.Add(time.Minute).Unix(), expires); got != tr("今天重置流量") {
		t.Fatal(got)
	}
	if got := resetCaption(now, now.Add(12*time.Minute).Unix(), expires); got != strings.ReplaceAll(tr("{0} 天后重置流量"), "{0}", "1") {
		t.Fatal(got)
	}
}
