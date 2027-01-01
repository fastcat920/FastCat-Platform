// Package fcboard contains trusted backup conversion scripts. Uploaded bytes
// are data on stdin only, never interpreter arguments or executable SQL.
package fcboard

import (
	"bytes"
	"context"
	"embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os/exec"
)

//go:embed community.py normalize.py totals.py line_review.py upload.py
var scripts embed.FS

// Use the adapter shipped with this build, even with an older mounted runtime.
// The trusted external directory supplies only the reviewed FCBoard libraries.
//
//go:embed render.php
var Renderer string

func Convert(ctx context.Context, files [][]byte) ([]byte, error) {
	var stdin bytes.Buffer
	for _, file := range files {
		binary.Write(&stdin, binary.BigEndian, uint32(len(file)))
		stdin.Write(file)
	}
	var code bytes.Buffer
	code.WriteString("import sys,types,resource\nresource.setrlimit(resource.RLIMIT_CPU,(40,41))\nif sys.platform=='linux':resource.setrlimit(resource.RLIMIT_AS,(768<<20,768<<20))\n")
	for _, name := range []string{"community", "normalize", "totals", "line_review", "upload"} {
		data, err := scripts.ReadFile(name + ".py")
		if err != nil {
			return nil, err
		}
		literal, _ := json.Marshal(string(data))
		code.WriteString("m=sys.modules['" + name + "']=types.ModuleType('" + name + "')\nexec(" + string(literal) + ",m.__dict__)\n")
	}
	code.WriteString("m.main()")
	cmd := exec.CommandContext(ctx, "python3", "-I", "-B", "-c", code.String())
	cmd.Env = []string{"LC_ALL=C", "PYTHONUTF8=1"}
	cmd.Stdin = &stdin
	var output bytes.Buffer
	cmd.Stdout = &output
	if err := cmd.Run(); err != nil || output.Len() > 65<<20 {
		return nil, errors.New("invalid migration backup")
	}
	return output.Bytes(), nil
}
