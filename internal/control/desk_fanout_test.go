package control

import "testing"

func BenchmarkDeskFanout(b *testing.B) {
	clients := map[chan struct{}]bool{}
	for i := 0; i < 1000; i++ {
		clients[make(chan struct{}, 1)] = true
	}
	h := deskEvents{clients: map[string]map[chan struct{}]bool{"staff": clients}}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.signal("staff")
		for ch := range clients {
			<-ch
		}
	}
}
