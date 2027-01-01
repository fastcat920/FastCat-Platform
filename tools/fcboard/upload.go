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
	"fmt"
	"io"
	"os/exec"
)

//go:embed community.py normalize.py totals.py line_review.py upload.py
var scripts embed.FS

// Use the adapter shipped with this build, even with an older mounted runtime.
// The trusted external directory supplies only the reviewed FCBoard libraries.
//
//go:embed render.php
var Renderer string

const UploadLimit = 256 << 20
const SnapshotLimit = 384 << 20

var ErrOutputLimit = errors.New("migration conversion output too large")
var ErrMemory = errors.New("migration conversion memory exhausted")

type Input struct {
	Size   uint32
	Reader io.Reader
}

func Convert(ctx context.Context, files []Input) ([]byte, error) {
	return convert(ctx, files, "m.main()", 65<<20, 768)
}
func ConvertData(ctx context.Context, files []Input) ([]byte, error) {
	return convert(ctx, files, "m.main(data_only=True)", SnapshotLimit, 1536)
}
func convert(ctx context.Context, files []Input, entry string, limit, memoryMiB int) ([]byte, error) {
	var parts []io.Reader
	for _, file := range files {
		parts = append(parts, bytes.NewReader(binary.BigEndian.AppendUint32(nil, file.Size)))
		if file.Size > 0 {
			parts = append(parts, file.Reader)
		}
	}
	var code bytes.Buffer
	fmt.Fprintf(&code, "import sys,types,resource\nresource.setrlimit(resource.RLIMIT_CPU,(100,101))\nif sys.platform=='linux':resource.setrlimit(resource.RLIMIT_AS,(%[1]d<<20,%[1]d<<20))\n", memoryMiB)
	for _, name := range []string{"community", "normalize", "totals", "line_review", "upload"} {
		data, err := scripts.ReadFile(name + ".py")
		if err != nil {
			return nil, err
		}
		literal, _ := json.Marshal(string(data))
		code.WriteString("m=sys.modules['" + name + "']=types.ModuleType('" + name + "')\nexec(" + string(literal) + ",m.__dict__)\n")
	}
	code.WriteString("try:\n " + entry + "\nexcept MemoryError: sys.exit(72)\n")
	cmd := exec.CommandContext(ctx, "python3", "-I", "-B", "-c", code.String())
	cmd.Env = []string{"LC_ALL=C", "PYTHONUTF8=1"}
	cmd.Stdin = io.MultiReader(parts...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	var output bytes.Buffer
	_, readErr := output.ReadFrom(io.LimitReader(stdout, int64(limit)+1))
	if output.Len() > limit || readErr != nil {
		_ = stdout.Close()
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if output.Len() > limit {
		return nil, ErrOutputLimit
	}
	if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 72 {
		return nil, ErrMemory
	}
	if err != nil || readErr != nil {
		return nil, errors.New("invalid migration backup")
	}
	return output.Bytes(), nil
}
