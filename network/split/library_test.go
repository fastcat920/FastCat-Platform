package split

import "testing"

func TestLiveLibrary(t *testing.T) {
	var files [3][]byte
	for i, set := range [][]string{{"example.com", "google.cn"}, {"2.2.2.0/24"}, {"2001:db8::/32"}} {
		files[i], _ = Pack(set)
	}
	l, e := Load(files)
	if e != nil {
		t.Fatal(e)
	}
	p := NewWithLibrary(Config{Rules: []Rule{{"a.example.com", false}}}, l)
	for h, w := range map[string]bool{"a.example.com": false, "b.example.com": true, "badexample.com": false, "google.cn": false, "2.2.2.1": true, "2001:db8::1": true, "8.8.8.8": false, "192.168.0.1": true} {
		if p.Direct(h) != w {
			t.Error(h)
		}
	}
	p = NewWithLibrary(Config{SkipIPs: true, SkipDomains: true}, l)
	if p.Direct("example.com") || p.Direct("2.2.2.1") {
		t.Fatal("disabled")
	}
}
