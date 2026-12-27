package supportai

import (
	"strings"
	"testing"
)

func TestDraftFrames(t *testing.T) {
	var buf strings.Builder
	c := Connection{Key: "test-credential", Emit: func(d string) error { buf.WriteString(d); return nil }}
	for _, input := range []string{
		"data: {\"choices\":[{\"delta\":{\"content\":\"你好\"}}]}\n\ndata: [DONE]\n",
		"data: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"你好\"}}\ndata: {\"type\":\"message_stop\"}\n",
	} {
		buf.Reset()
		_, e := c.frames(strings.NewReader(input))
		if e != nil || buf.String() != "你好" {
			t.Fatal(e)
		}
	}
	buf.Reset()
	_, e := c.frames(strings.NewReader("data: {\"delta\":{\"text\":\"test-\"}}\ndata: {\"delta\":{\"text\":\"credential\"}}\n"))
	if e == nil || buf.Len() != 0 {
		t.Fatal("credential not blocked")
	}
}
