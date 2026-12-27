package supportai

import (
	"bufio"
	"encoding/json"
	"io"
	"strings"
	"unicode/utf8"
)

// Normalize provider frames to the same completion used by the non-streaming path.
// Hold a possible key prefix back so a split credential never reaches the caller.
func (c Connection) frames(r io.Reader) ([]byte, error) {
	var text strings.Builder
	var used Usage
	sent := 0
	finished := false
	scan := bufio.NewScanner(io.LimitReader(r, 4<<20))
	scan.Buffer(make([]byte, 4096), 256<<10)
	for scan.Scan() {
		line := scan.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		raw := strings.TrimSpace(line[5:])
		if raw == "[DONE]" {
			finished = true
			break
		}
		var v struct {
			Type    string
			Error   json.RawMessage
			Choices []struct {
				Index  int
				Delta  struct{ Content string }
				Finish string `json:"finish_reason"`
			}
			Delta struct {
				Text string
				Stop string `json:"stop_reason"`
			}
			Usage struct {
				Prompt     int `json:"prompt_tokens"`
				Completion int `json:"completion_tokens"`
				Output     int `json:"output_tokens"`
			}
			Message struct {
				Usage struct {
					Input int `json:"input_tokens"`
				}
			}
		}
		if json.Unmarshal([]byte(raw), &v) != nil || v.Type == "error" || len(v.Error) > 0 {
			return nil, ErrRequest
		}
		if v.Type == "message_stop" {
			finished = true
			break
		}
		if v.Delta.Stop == "max_tokens" {
			return nil, Failure("truncated")
		}
		used.Input = max(used.Input, v.Usage.Prompt, v.Message.Usage.Input)
		used.Output = max(used.Output, v.Usage.Completion, v.Usage.Output)
		chunk := v.Delta.Text
		if len(v.Choices) > 0 {
			if v.Choices[0].Finish == "length" {
				return nil, Failure("truncated")
			}
			chunk = v.Choices[0].Delta.Content
		}
		if chunk == "" {
			continue
		}
		text.WriteString(chunk)
		s := text.String()
		if len(s) > 48000 || strings.ContainsRune(chunk, 0) || len(c.Key) >= 8 && strings.Contains(s, c.Key) {
			return nil, ErrRequest
		}
		end := len(s)
		for n := min(len(c.Key)-1, len(s)); n > 0; n-- {
			if strings.HasSuffix(s, c.Key[:n]) {
				end -= n
				break
			}
		}
		if end > sent && utf8.ValidString(s[sent:end]) {
			if err := c.Emit(s[sent:end]); err != nil {
				return nil, err
			}
			sent = end
		}
	}
	if scan.Err() != nil || !finished {
		return nil, Failure("network")
	}
	s := text.String()
	return json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": s}}}, "content": []any{map[string]string{"type": "text", "text": s}}, "usage": map[string]int{"input_tokens": used.Input, "output_tokens": used.Output}})
}
