// FastCat desktop hosts use native Win32 or GTK controls, the shared
// application protocol and embedded core. No web view or separate worker.
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/desktopupdate"
	"fastcat.local/platform/sdk/remote"
	"fastcat.local/platform/sdk/terminal"
)

var packed, packageVersion string
var errVault = errors.New("storage")

type device struct{ key *ecdsa.PrivateKey }

func (d device) PublicDER() []byte { v, _ := x509.MarshalPKIXPublicKey(&d.key.PublicKey); return v }
func (d device) SignMessage(msg []byte) []byte {
	h := sha256.Sum256(msg)
	out, _ := ecdsa.SignASN1(rand.Reader, d.key, h[:])
	return out
}

type secrets struct {
	Device  []byte
	Session string
}
type vault interface {
	Load() (secrets, error)
	Save(secrets) error
}
type app struct {
	toolsOpen          bool
	connectedAt        time.Time
	installEpoch       atomic.Uint64
	accepted           *acceptedInstall
	restoreAt          time.Time
	handoff            *desktopupdate.Handoff
	receipt            *desktopupdate.Receipt
	idle               bool
	idleTried          int64
	core               *terminal.Engine
	vault              vault
	saved              secrets
	cache              string
	dir                string
	settings           []byte
	target             remote.Target
	lab                bool
	warned             int64
	warnedAt           time.Time
	tracking           bool
	updatePrefs        updatePreferences
	backgroundBuild    int64
	backgroundReady    int64
	progressPercent    int64
	nextUpdateHealth   time.Time
	status             state
	overview           overview
	latency            latencyReport
	expanded           map[string]bool
	page               string
	locale             string
	checkout           *basket
	confirm            *confirmation
	couponClaim        api.CouponClaim
	selected, group    string
	chatSnapshot       api.Thread
	humanKey           string
	before, visibleSeq int64
	code, challenge    string
	storedRevision     int64
	system             bool
	adapter            bool
	qrExpiry           int64
	unread             int64
	alerts             desktopNotices
	refreshAt          time.Time
}

func atomicFile(path string, data []byte) error {
	f, e := os.CreateTemp(filepath.Dir(path), "fc-config-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(data); e == nil {
		e = f.Sync()
	}
	if closeErr := f.Close(); e == nil {
		e = closeErr
	}
	if e != nil {
		return e
	}
	return os.Rename(f.Name(), path)
}

func (a *app) setup() error {
	var config map[string]any
	if json.Unmarshal(a.settings, &config) != nil || config["oss"] == nil || !a.target.Valid() {
		return errors.New("configuration")
	}
	if !a.lab {
		var release struct {
			OSS remote.Bootstrap `json:"oss"`
		}
		if remote.Decode(a.settings, &release) != nil || release.OSS.Validate() != nil {
			return errors.New("configuration")
		}
	} else if config["test_target"] == nil || config["root"] == nil {
		return errors.New("configuration")
	}
	if e := os.MkdirAll(a.dir, 0700); e != nil {
		return errVault
	}
	if a.core != nil {
		a.core.Close()
		a.core = nil
	}
	data, e := a.vault.Load()
	if e != nil {
		return errVault
	}
	var key *ecdsa.PrivateKey
	if len(data.Device) == 0 {
		key, e = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if e == nil {
			data.Device, e = key.Bytes()
		}
		if e != nil || a.vault.Save(data) != nil {
			return errVault
		}
	} else {
		key, e = ecdsa.ParseRawPrivateKey(elliptic.P256(), data.Device)
	}
	if e != nil {
		return errVault
	}
	a.saved = data
	a.loadUpdatePreferences()
	a.storedRevision = 0
	if b, e := os.ReadFile(filepath.Join(a.dir, "remote.json")); e == nil && len(b) <= remote.MaxSize {
		a.cache = string(b)
	}
	config["remote_cache"] = a.cache
	config["update_dir"] = filepath.Join(a.dir, "updates")
	config["name"] = map[string]string{"linux": "Linux", "windows": "Windows"}[a.target.Platform]
	config["target"] = a.target
	b, _ := json.Marshal(config)
	core, e := terminal.New(string(b), device{key}, data.Session)
	if e != nil {
		var code api.Error
		if errors.As(e, &code) && strings.HasPrefix(code.Code, "config_") {
			return code
		}
		return errors.New("configuration")
	}
	a.core = core
	if e = a.call("status", nil, &a.status); e != nil {
		return e
	}
	a.page = "login"
	if a.status.Logged {
		a.page = "home"
		a.selected, a.group = a.status.PreferredLine, a.status.PreferredGroup
	}
	return nil
}
func (a *app) close() {
	if a.core != nil {
		a.core.Close()
	}
	if a.handoff != nil {
		a.handoff.Commit()
	}
}
func (a *app) call(op string, args, out any) error {
	if a.core == nil {
		return errors.New("configuration")
	}
	var body []byte
	if args != nil {
		body, _ = json.Marshal(args)
	}
	reply := []byte(a.core.Invoke(op, string(body)))
	if session := a.core.SavedSession(); session != a.saved.Session {
		next := a.saved
		next.Session = session
		if e := a.vault.Save(next); e != nil {
			a.core.Close()
			a.core = nil
			return errVault
		}
		a.saved = next
	}
	if revision := a.core.RemoteRevision(); revision > 0 && revision != a.storedRevision {
		if raw := a.core.SavedRemote(); raw != "" && raw != a.cache {
			if atomicFile(filepath.Join(a.dir, "remote.json"), []byte(raw)) != nil {
				return errVault
			}
			a.cache = raw
		}
		a.storedRevision = revision
	}
	var fault struct{ Error string }
	if json.Unmarshal(reply, &fault) == nil && fault.Error != "" {
		if fault.Error == "unauthorized" && a.saved.Session == "" {
			a.reset()
		}
		return errors.New(fault.Error)
	}
	if out == nil {
		return nil
	}
	// Decode to new values in callers. Nil update and omitted fields must clear
	// previous state even if a signed release is later withdrawn.
	if p, ok := out.(*state); ok {
		*p = state{}
	}
	if e := json.Unmarshal(reply, out); e != nil {
		return errors.New("unavailable")
	}
	return nil
}
func (a *app) reset() {
	a.restoreAt = time.Time{}
	a.page = "login"
	a.status = state{Remote: a.status.Remote}
	a.adapter = false
	a.system = false
	a.overview = overview{}
	a.latency = latencyReport{}
	a.expanded = nil
	a.selected = ""
	a.group = ""
	a.confirm = nil
	a.couponClaim = api.CouponClaim{}
	a.checkout = nil
	a.chatSnapshot = api.Thread{}
	a.humanKey = ""
	a.visibleSeq = 0
	a.before = 0
	a.unread = 0
	a.alerts = desktopNotices{}
	a.challenge = ""
	a.code = ""
}
func main() {
	runtime.LockOSThread()
	data, e := base64.StdEncoding.DecodeString(packed)
	v, tagged := strings.CutPrefix(packageVersion, "fastcat-version:")
	version, build, ok := strings.Cut(v, "+")
	number, err := strconv.ParseInt(build, 10, 64)
	if e != nil || err != nil || len(data) == 0 || !ok || !tagged || !remote.Host(runtime.GOOS, version, number).Valid() {
		fmt.Fprintln(os.Stderr, "Missing FastCat bootstrap")
		os.Exit(2)
	}
	dir, e := os.UserConfigDir()
	if e != nil {
		os.Exit(2)
	}
	app := &app{settings: data, target: remote.Host(runtime.GOOS, version, number), dir: filepath.Join(dir, "FastCat", "native")}
	if len(os.Args) == 2 && os.Args[1] == desktopupdate.Helper {
		if desktopupdate.RunHelper(app.target) != nil {
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == desktopupdate.Recover {
		if desktopupdate.RunRecovery(app.target) != nil {
			os.Exit(1)
		}
		return
	}
	app.receipt = desktopupdate.ReadReceipt(app.target, os.Args[1:])
	app.vault = platformVault(app.dir)
	if e = prepareLab(app); e != nil {
		fmt.Fprintln(os.Stderr, "Invalid lab configuration")
		os.Exit(2)
	}
	if !app.lab {
		_ = app.language("")
	}
	guard, receipt, recovering := desktopupdate.Begin(app.target, app.receipt)
	if recovering {
		return
	}
	app.receipt = receipt
	if e = runWindow(app); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
	guard.Clean()
}
