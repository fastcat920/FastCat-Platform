//go:build fcplab

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fastcat.local/platform/internal/experience"
	"fastcat.local/platform/sdk/remote"
	"fmt"
	"net/http"
	"os"
)

func init() {
	desktopExercise = func(ctx context.Context, s experience.Scene) error {
		exercise := os.Getenv("FCP_EXERCISE")
		if exercise != "upgrade" && exercise != "release-ui" {
			return nil
		}
		cert, e := x509.ParseCertificate(s.Config.DER)
		if e != nil {
			return e
		}
		root := x509.NewCertPool()
		root.AddCert(cert)
		tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: root}}
		defer tr.CloseIdleConnections()
		s.API.ReleaseTransport = tr
		s.API.DesktopUpdateKey = os.Getenv("FCP_UPDATE_PUBLIC_KEY")
		const route = "/lab/updates/FastCat.AppImage"
		if exercise == "release-ui" {
			// Isolated metadata fixture. No private file, external download or executable.
			pub, key, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				return err
			}
			s.API.DesktopUpdateKey = base64.StdEncoding.EncodeToString(pub)
			data := []byte("FastCat desktop browser test")
			artifact := remote.Artifact{Arch: "x64", Format: "appimage", URL: s.Config.Base + route, Size: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}
			proof, err := (remote.DesktopProof{MinimumUpdater: 1}).Sign(key, "linux", remote.Update{Build: 121, Version: "1.2.1", Artifact: artifact})
			if err != nil {
				return err
			}
			s.Mux.HandleFunc("GET "+route, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = w.Write(data)
			})
			s.Mux.HandleFunc("GET "+route+".fcp.json", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode(proof) })
			return nil
		}
		for _, suffix := range []string{"", ".fcp.json"} {
			name := "/tmp/release/FastCat.AppImage" + suffix
			if f, e := os.Lstat(name); e != nil || !f.Mode().IsRegular() {
				return errors.New("missing update fixture")
			}
			s.Mux.HandleFunc("GET "+route+suffix, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/octet-stream")
				http.ServeFile(w, r, name)
			})
		}
		r := remote.Release{Platform: "linux", Build: 2, Version: "0.1.0", Notes: "Desktop update lab", Rollout: 10000,
			Desktop:   &remote.DesktopPolicy{Mode: "normal", AutoInstall: true, ResumeVPN: true, ReminderHours: 1},
			Artifacts: []remote.Artifact{{Arch: remote.Host("linux", "0.1.0", 1).Arch, Format: "appimage", URL: s.Config.Base + route}}}
		return s.Admin.Do(ctx, "POST", "/v1/admin/releases/apply", map[string]any{"previous": 0, "action": "publish", "release": r}, nil)
	}
}
