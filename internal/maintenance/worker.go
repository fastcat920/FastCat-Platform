package maintenance

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/install"
	"fastcat.local/platform/internal/release"
)

// Worker runs under a separate systemd oneshot, with a root-owned installation
// directory. Only the signed command arrives over an untrusted pipe.
type Worker struct {
	Dir     string
	Key     ed25519.PublicKey
	Restart func() error
	Health  func() error
	HTTP    *http.Client
}

func writeReceipt(dir string, r api.AgentReceipt) error {
	f, e := os.CreateTemp(dir, ".receipt-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(r)
	if e == nil {
		e = f.Chmod(0644)
	}
	if e == nil {
		e = f.Sync()
	}
	if err := f.Close(); e != nil || err != nil {
		return errors.Join(e, err)
	}
	if e = os.Rename(f.Name(), filepath.Join(dir, "maintenance.json")); e != nil {
		return e
	}
	d, e := os.Open(dir)
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
}
func (w Worker) Process(ctx context.Context, raw []byte) error {
	if w.Dir == "" || w.Restart == nil || w.Health == nil || len(w.Key) != ed25519.PublicKeySize || len(raw) > 4096 {
		return release.ErrInvalid
	}
	pinFile, e := os.ReadFile(filepath.Join(w.Dir, "control.json"))
	if e != nil {
		return e
	}
	var pin api.CommandPin
	if json.Unmarshal(pinFile, &pin) != nil || !machine.MatchString(pin.Host) || len(pin.Key) != ed25519.PublicKeySize {
		return release.ErrInvalid
	}
	var receipt api.AgentReceipt
	path := filepath.Join(w.Dir, "maintenance.json")
	data, e := os.ReadFile(path)
	if e == nil {
		if json.Unmarshal(data, &receipt) != nil || !ValidReceipt(receipt) {
			return release.ErrInvalid
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	var task api.AgentCommand
	if len(bytes.TrimSpace(raw)) > 0 {
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&task) != nil || decoder.Decode(new(any)) != io.EOF {
			return release.ErrInvalid
		}
		if task.Seq <= receipt.Seq && task.ID == receipt.ID {
			task = api.AgentCommand{}
		} else if !Verify(pin, task, receipt.Seq, time.Now()) {
			return release.ErrInvalid
		}
	}
	installer := install.Installer{Dir: w.Dir, Key: w.Key, Restart: w.Restart}
	// An idle tick only renews liveness. Recheck the binary after a local
	// installation, a pending command or an interrupted state transition.
	if receipt.Current != "" && task.ID == "" && receipt.State != "running" {
		manifest, err := os.Stat(filepath.Join(w.Dir, "state.json"))
		stamp, se := os.Stat(path)
		if err == nil && se == nil && stamp.ModTime().After(manifest.ModTime()) {
			now := time.Now()
			return os.Chtimes(path, now, now)
		}
	}
	syncVersion := func() (install.State, error) {
		st, err := installer.Status()
		if err != nil || st.Active.Build < 1 || st.Active.Component != "agent" {
			return st, release.ErrInvalid
		}
		receipt.Current = Tag(st.Active)
		receipt.Previous = Tag(st.Previous)
		receipt.Highest = st.Highest
		return st, nil
	}
	st, e := syncVersion()
	if e != nil {
		return e
	}
	if receipt.State == "running" {
		receipt.State = "failed"
		receipt.Reason = "interrupted"
		return writeReceipt(w.Dir, receipt)
	}
	if task.ID == "" {
		return writeReceipt(w.Dir, receipt)
	}
	// Persist before invoking systemd, so retries or a crash cannot run it twice.
	receipt.ID = task.ID
	receipt.Seq = task.Seq
	receipt.State = "running"
	receipt.Reason = ""
	if e = writeReceipt(w.Dir, receipt); e != nil {
		return e
	}
	reason := ""
	if receipt.Current != task.From {
		reason = "version_changed"
	} else {
		switch task.Action {
		case "check":
			if w.Health() != nil {
				reason = "self_test"
			}
		case "restart":
			if w.Restart() != nil {
				reason = "restart"
			}
		case "upgrade":
			if Build(task.To) <= st.Highest {
				reason = "version_changed"
			} else {
				reason = w.upgrade(ctx, installer, task)
			}
		case "rollback":
			if task.To != receipt.Previous {
				reason = "version_changed"
			} else if installer.Rollback() != nil {
				reason = "rollback"
			}
		default:
			return release.ErrInvalid
		}
	}
	if _, e = syncVersion(); e != nil {
		return e
	}
	if reason == "" && receipt.Current != task.To {
		reason = "verification"
	}
	receipt.State = "succeeded"
	if reason != "" {
		receipt.State = "failed"
		receipt.Reason = reason
	}
	return writeReceipt(w.Dir, receipt)
}

func (w Worker) upgrade(ctx context.Context, i install.Installer, task api.AgentCommand) string {
	raw, e := os.ReadFile(filepath.Join(w.Dir, "download"))
	if e != nil {
		return "download"
	}
	base := strings.TrimSpace(string(raw))
	u, e := url.Parse(base)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" || u.Path != "/agent-dist/"+runtime.GOARCH {
		return "download"
	}
	client := http.Client{Timeout: 180 * time.Second}
	if w.HTTP != nil {
		client.Transport = w.HTTP.Transport
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	fetch := func(name string) (io.ReadCloser, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/"+name, nil)
		if err != nil {
			return nil, err
		}
		res, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		if res.StatusCode != http.StatusOK {
			res.Body.Close()
			return nil, release.ErrInvalid
		}
		return res.Body, nil
	}
	f, e := fetch("agent.json")
	if e != nil {
		return "download"
	}
	data, e := io.ReadAll(io.LimitReader(f, 32769))
	f.Close()
	var m release.Manifest
	if e != nil || len(data) > 32768 || json.Unmarshal(data, &m) != nil || m.Verify(w.Key) != nil || Tag(m) != task.To || m.SHA != task.SHA || m.OS != runtime.GOOS || m.Arch != runtime.GOARCH || m.Component != "agent" {
		return "verification"
	}
	body, e := fetch("agent")
	if e != nil {
		return "download"
	}
	defer body.Close()
	if e = i.Apply(m, body); e != nil {
		if errors.Is(e, install.ErrRollback) {
			return "restored"
		}
		if errors.Is(e, release.ErrInvalid) {
			return "verification"
		}
		return "release"
	}
	return ""
}
