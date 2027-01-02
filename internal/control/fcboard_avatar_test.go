package control

import (
	"archive/zip"
	"bytes"
	"testing"
)

func TestFCBoardAvatarArchiveRejectsBadInputs(t *testing.T) {
	const name = "0123456789abcdef0123456789abcdef.webp"
	for scenario, files := range map[string][]string{
		"missing":     {"unrelated.webp"},
		"duplicate":   {name, "avatars/" + name},
		"relative":    {"../" + name},
		"absolute":    {"/" + name},
		"bad image":   {"avatars/" + name},
		"large image": {name},
	} {
		t.Run(scenario, func(t *testing.T) {
			var b bytes.Buffer
			w := zip.NewWriter(&b)
			for _, path := range files {
				f, err := w.Create(path)
				if err != nil {
					t.Fatal(err)
				}
				data := []byte("broken")
				if scenario == "large image" {
					data = make([]byte, (512<<10)+1)
				}
				if _, err = f.Write(data); err != nil {
					t.Fatal(err)
				}
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			x := FCBoardSnapshot{Users: []FCBoardUser{{ID: 2, AvatarPath: name}}}
			if err := x.attachAvatars(b.Bytes()); err != errAvatarArchive || len(x.Users[0].avatar) > 0 {
				t.Fatal("unusable profile accepted")
			}
		})
	}
}
