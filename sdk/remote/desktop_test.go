package remote

import "testing"

func TestMinimumRelease(t *testing.T) {
	for _, v := range []struct {
		got, want string
		ok        bool
	}{{"12", "12.0", true}, {"10.0.999", "10.0.1000", false}, {"6.10.3", "6.9", true}, {"", "6", false}, {"", "", true}, {"1.12.3", "1.12.4", false}} {
		if meetsMinimum(v.got, v.want) != v.ok {
			t.Fatal(v)
		}
	}
}
