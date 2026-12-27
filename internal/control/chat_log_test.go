package control

import "testing"

func TestChatLog(t *testing.T) {
	if !validChatLog([]byte("错误\n日志")) {
		t.Fatal("valid")
	}
	for _, b := range [][]byte{nil, {0}, {255}, {27}, make([]byte, 524289)} {
		if validChatLog(b) {
			t.Fatal("invalid")
		}
	}
}
