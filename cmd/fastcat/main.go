// Command fastcat manages one FastCat deployment. Administrative credentials
// use a one-command staff session. Enrollment secrets are read from stdin.
package main

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/install"
	"fastcat.local/platform/internal/maintenance"
	"fastcat.local/platform/internal/release"
	"fastcat.local/platform/internal/strictjson"
	"fastcat.local/platform/network/service"
	"fastcat.local/platform/sdk/client"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func main() {
	if e := run(os.Args[1:]); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
func run(args []string) error {
	if len(args) == 0 {
		return errors.New("fastcat sign|invite|enroll|apply|line|path|fleet|diagnose|validate|install|rollback|status|maintenance")
	}
	if args[0] == "sign" {
		return sign(args[1:])
	}
	f := flag.NewFlagSet("fastcat", flag.ContinueOnError)
	dir := f.String("dir", "/opt/fastcat", "root-owned Agent installation directory")
	state := f.String("state", "/var/lib/fastcat", "private Agent state directory")
	id := f.String("id", "", "host identifier")
	role := f.String("role", "", "host role")
	in := f.String("file", "", "artifact or deployment JSON path")
	key := f.String("public-key", "", "trusted Ed25519 release public key file (hex)")
	manifest := f.String("manifest", "", "signed release manifest file")
	pin := f.Bool("pin", false, "print public control identity after machine enrollment")
	staged := f.Bool("stage", false, "validate executable only, without starting systemd")
	if e := f.Parse(args[1:]); e != nil {
		return e
	}
	timeout := time.Minute
	if args[0] == "maintenance" {
		timeout = 4 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	remote := client.Client{Base: os.Getenv("FCP_API"), Token: os.Getenv("FCP_ADMIN")}
	switch args[0] {
	case "invite", "fleet", "diagnose", "apply", "line", "path":
		var err error
		var finish func()
		remote, finish, err = operator(ctx, remote, os.Getenv("FCP_STAFF"), os.Stdin)
		if err != nil {
			return err
		}
		defer finish()
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	switch args[0] {
	case "invite":
		// Only emit the one-time code when stdout is a pipe or a private file.
		if fi, e := os.Stdout.Stat(); e != nil || fi.Mode()&os.ModeCharDevice != 0 || fi.Mode().IsRegular() && fi.Mode().Perm()&0077 != 0 {
			return errors.New("redirect invitation to a protected file or pipe")
		}
		var inv api.Invitation
		if e := remote.Do(ctx, "POST", "/v1/admin/enrollments", api.EnrollRequest{ID: *id, Role: *role}, &inv); e != nil {
			return e
		}
		_, e := fmt.Fprintln(os.Stdout, inv.Token)
		return e
	case "enroll":
		if u, e := url.Parse(remote.Base); e != nil || u.Scheme != "https" {
			return errors.New("HTTPS enrollment required")
		}
		remote.Token = ""
		b, e := io.ReadAll(io.LimitReader(os.Stdin, 256))
		if e != nil {
			return e
		}
		if e = service.Bind(ctx, remote, *state, strings.TrimSpace(string(b))); e != nil || !*pin {
			return e
		}
		creds, e := service.Load(*state)
		if e != nil || creds.Host.Role != "host" {
			return service.ErrConfig
		}
		return enc.Encode(api.CommandPin{Host: creds.Host.ID, Key: creds.Host.GrantKey})
	case "diagnose":
		var paths []api.PathHealth
		if e := remote.Do(ctx, "GET", "/v1/admin/paths", nil, &paths); e != nil {
			return e
		}
		return enc.Encode(paths)
	case "fleet":
		var fleet []api.FleetMember
		if e := remote.Do(ctx, "GET", "/v1/admin/fleet", nil, &fleet); e != nil {
			return e
		}
		return enc.Encode(fleet)
	case "line", "path":
		file, err := os.Open(*in)
		if err != nil {
			return err
		}
		defer file.Close()
		raw, err := io.ReadAll(io.LimitReader(file, (1<<20)+1))
		if err != nil {
			return err
		}
		var body any = &api.Provision{}
		if args[0] == "path" {
			body = &api.Path{}
		}
		if strictjson.Decode(raw, body, 1<<20) != nil {
			return errors.New("invalid line or path")
		}
		return remote.Do(ctx, "POST", "/v1/admin/"+args[0]+"s", body, nil)
	case "validate", "apply":
		b, e := os.ReadFile(*in)
		if e != nil {
			return e
		}
		var d api.Deployment
		if e = json.Unmarshal(b, &d); e != nil {
			return e
		}
		if _, e = service.Parse(d.Spec); e != nil {
			return e
		}
		if args[0] == "validate" {
			return nil
		}
		return remote.Do(ctx, "POST", "/v1/admin/deployments", d, nil)
	case "install", "rollback", "status", "maintenance":
		raw, e := os.ReadFile(*key)
		if e != nil {
			return e
		}
		pub, e := hex.DecodeString(strings.TrimSpace(string(raw)))
		if e != nil || len(pub) != ed25519.PublicKeySize {
			return release.ErrInvalid
		}
		installer := install.Installer{Dir: *dir, Key: pub}
		installer.Restart = func() error {
			binary := filepath.Join(*dir, "agent")
			if err := exec.CommandContext(ctx, binary, "-self-test").Run(); err != nil {
				return err
			}
			if *staged {
				return nil
			}
			if e := exec.CommandContext(ctx, "systemctl", "restart", "fastcat-agent.service").Run(); e != nil {
				return e
			}
			for range 3 {
				select {
				case <-time.After(time.Second):
				case <-ctx.Done():
					return ctx.Err()
				}
				if e := exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", "fastcat-agent.service").Run(); e != nil {
					return e
				}
			}
			return nil
		}
		if args[0] == "maintenance" {
			if *staged {
				return errors.New("staging not supported in maintenance")
			}
			data, err := io.ReadAll(io.LimitReader(os.Stdin, 4097))
			if err != nil {
				return err
			}
			worker := maintenance.Worker{Dir: *dir, Key: pub, Restart: installer.Restart, Health: func() error {
				if err := exec.CommandContext(ctx, filepath.Join(*dir, "agent"), "-self-test").Run(); err != nil {
					return err
				}
				return exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", "fastcat-agent.service").Run()
			}}
			return worker.Process(ctx, data)
		}
		if args[0] == "status" {
			s, e := installer.Status()
			if e != nil {
				return e
			}
			return enc.Encode(s)
		}
		if args[0] == "rollback" {
			return installer.Rollback()
		}
		m, e := os.ReadFile(*manifest)
		if e != nil {
			return e
		}
		var meta release.Manifest
		if e = json.Unmarshal(m, &meta); e != nil {
			return e
		}
		file, e := os.Open(*in)
		if e != nil {
			return e
		}
		defer file.Close()
		return installer.Apply(meta, file)
	}
	return errors.New("unknown operation")
}
