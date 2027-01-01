package terminal

import (
	"testing"
	"time"
)

func TestChatWakeAndRenew(t *testing.T) {
	for _, renew := range []bool{true, false} {
		f := &chatFeed{sync: make(chan struct{}, 1), done: make(chan struct{}), renew: renew}
		m := &Engine{chatFeed: f}
		f.sync <- struct{}{}
		if m.Invoke("chatWaitActive", "") != "true" {
			t.Fatal("missed live event")
		}
		if m.chatWait(time.Millisecond) != "true" {
			t.Fatal("missed fallback")
		}
		close(f.done)
		if (m.chatWait(time.Second) == "true") != renew || m.chatFeed != nil {
			t.Fatal("incorrect reconnect behavior")
		}
	}
}
