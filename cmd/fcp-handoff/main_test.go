package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"fastcat.local/platform/internal/cutover"
	"fastcat.local/platform/internal/experience"
	"fastcat.local/platform/internal/rehearsal"
)

func TestCommands(t *testing.T) {
	ctx := t.Context()
	x, _, e := rehearsal.Example(20)
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(x)
	var out bytes.Buffer
	invoke := func(dsn string, src []byte, args ...string) error {
		t.Helper()
		out.Reset()
		return run(ctx, args, dsn, bytes.NewReader(src), &out)
	}
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(invoke("", raw, "review-access"))
	var summary cutover.AccessReport
	must(json.Unmarshal(out.Bytes(), &summary))
	if len(summary.Issues) != 0 || summary.Matched != 20 {
		t.Fatal("unreviewed access")
	}
	var drift cutover.Export
	must(json.Unmarshal(raw, &drift))
	drift.Accounts[0].SourceLines = nil
	drift.Accounts[1].SourceLines = &[]string{}
	drift.Accounts[2].SourceLines = &[]string{"entry-1", "private"}
	drift.Accounts[3].SourceLines = &[]string{"alternate"}
	revised, e := json.Marshal(drift)
	must(e)
	if e = invoke("", revised, "review-access"); !errors.Is(e, cutover.ErrHold) {
		t.Fatal(e)
	}
	must(json.Unmarshal(out.Bytes(), &summary))
	if summary.Matched != 16 || len(summary.Issues) != 4 || bytes.Contains(out.Bytes(), []byte("example.invalid")) || bytes.Contains(out.Bytes(), []byte("private")) {
		t.Fatal("incomplete or unsafe access report")
	}
	for i, why := range []string{"missing_source", "expanded", "reduced", "changed"} {
		if summary.Issues[i].Reason != why || summary.Issues[i].Row != i+1 {
			t.Fatalf("access issue %d: %+v", i, summary.Issues[i])
		}
	}
	for _, action := range []string{"check", "stage"} {
		if e = invoke("", revised, action); !errors.Is(e, cutover.ErrHold) {
			t.Fatal("drift allowed", action, e)
		}
	}
	must(invoke("", raw, "check"))
	var checked cutover.Summary
	must(json.Unmarshal(out.Bytes(), &checked))
	if checked.Accounts != 20 || bytes.Contains(out.Bytes(), []byte("example.invalid")) || bytes.Contains(out.Bytes(), []byte(x.Accounts[0].Credential)) {
		t.Fatal("unsafe report")
	}
	if e = invoke("", raw, "stage", "-approve", checked.Digest); !errors.Is(e, cutover.ErrHold) {
		t.Fatal("missing source fence")
	}
	if _, e := open(ctx, "postgres://operator@outside.invalid/target"); !errors.Is(e, usage) {
		t.Fatal("external DSN")
	}
	dsn := os.Getenv("FCP_TEST_DB")
	if dsn == "" {
		t.Skip("local fcp_lab only")
	}
	must(experience.Run(ctx, "127.0.0.1", dsn, true, func(sc experience.Scene) error {
		u, e := url.Parse(dsn)
		must(e)
		q := u.Query()
		q.Set("search_path", sc.API.DB.Config().ConnConfig.RuntimeParams["search_path"])
		u.RawQuery = q.Encode()
		d := u.String()
		must(invoke(d, raw, "stage", "-approve", checked.Digest, "-drained"))
		must(invoke(d, nil, "audit", "-batch", x.Batch, "-wave", "1"))
		var v cutover.Evidence
		read := func() []byte {
			t.Helper()
			b := bytes.Clone(out.Bytes())
			must(json.Unmarshal(b, &v))
			return b
		}
		data := read()
		for _, a := range []string{"open", "pause"} {
			must(invoke(d, data, a, "-batch", x.Batch, "-wave", "1", "-drained", "-approve", v.Digest))
			data = read()
		}
		file := filepath.Join(t.TempDir(), "adjustments.jsonl")
		must(invoke(d, nil, "export-return", "-batch", x.Batch, "-wave", "1", "-approve", v.Digest, "-out", file))
		contents, e := os.ReadFile(file)
		must(e)
		info, e := os.Stat(file)
		must(e)
		if info.Mode().Perm() != 0600 || bytes.Contains(contents, []byte(x.Accounts[0].Credential)) || bytes.Contains(contents, []byte("example.invalid")) {
			t.Fatal("private file")
		}
		must(v.VerifyReturn(bytes.NewReader(contents)))
		if v.VerifyReturn(bytes.NewReader(append(contents, contents...))) == nil || v.VerifyReturn(bytes.NewReader(contents[:len(contents)/2])) == nil {
			t.Fatal("bad proof")
		}
		if e = invoke(d, data, "hand_back", "-batch", x.Batch, "-wave", "1", "-drained", "-approve", v.Digest); !errors.Is(e, cutover.ErrHold) {
			t.Fatal("backfill unverified")
		}
		must(invoke(d, data, "hand_back", "-batch", x.Batch, "-wave", "1", "-drained", "-approve", v.Digest, "-read-back", file))
		if read() == nil || v.Owner != "returned" {
			t.Fatal("owner")
		}
		return nil
	}))
}
