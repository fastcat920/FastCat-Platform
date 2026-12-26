package main

import "testing"

func TestRemainingTraffic(t *testing.T) {
	for _, tt := range [][4]int64{{100, 0, 100, 100}, {80, 20, 60, 75}, {10, 12, 0, 0}, {0, 5, 0, 0}, {10, -1, 10, 100}} {
		left, pct := remainingTraffic(tt[0], tt[1])
		if left != tt[2] || int64(pct) != tt[3] {
			t.Errorf("quota and usage %v: got %d, %d%%", tt[:2], left, pct)
		}
	}
}
