package membudget

import "testing"

func TestPressure(t *testing.T) {
	if pressure(90, 30, 100, 2) || !pressure(90, 5, 100, 4) || pressure(90, 0, 1<<63, 1) || !pressure(1, 0, 100, ^uint64(0)) {
		t.Fatal("window budget")
	}
	_ = Pressure(0)
	for _, p := range []string{"ios", "tvos", "android", "macos", "windows", "linux"} {
		if budget(p) <= 0 {
			t.Fatal(p)
		}
	}
}
