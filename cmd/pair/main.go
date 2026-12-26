// Command pair runs the isolated two-device revocation test.
package main

import (
	"context"
	"errors"
	"fastcat.local/platform/internal/experience"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	bind := flag.String("ip", "127.0.0.1", "private interface IP")
	out := flag.String("out", "build/pair.cfg", "one-time test application fixture")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	if e := serve(ctx, *bind, *out); e != nil {
		log.Fatal(e)
	}
}
func serve(ctx context.Context, ip, out string) error {
	return experience.Run(ctx, ip, os.Getenv("FCP_TEST_DB"), false, func(scene experience.Scene) error {
		p, db, ch := scene.Config, scene.API.DB, scene.Done
		cfg, e := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		defer os.Remove(out)
		_, e = fmt.Fprintln(cfg, p.Encode())
		if ce := cfg.Close(); e != nil || ce != nil {
			return errors.Join(e, ce)
		}
		log.Print("pair ready")
		t := time.NewTicker(250 * time.Millisecond)
		defer t.Stop()
		prev := ""
		var finish time.Time
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case e := <-ch:
				return e
			case <-t.C:
			}
			var android, ios, used, revoked int64
			e = db.QueryRow(ctx, `SELECT COALESCE(sum(u.up+u.down) FILTER (WHERE d.name='Android'),0), COALESCE(sum(u.up+u.down) FILTER (WHERE d.name='iOS'),0), (SELECT used FROM accounts LIMIT 1), (SELECT count(*) FROM devices WHERE revoked AND name='Android') FROM usage_batches u JOIN grants g ON g.id=u.grant_id JOIN sessions s ON s.digest=g.session_digest JOIN devices d ON s.device_id=d.id`).Scan(&android, &ios, &used, &revoked)
			if e != nil {
				return e
			}
			msg := fmt.Sprintf("Android=%d iOS=%d account=%d revoked=%d", android, ios, used, revoked)
			if msg != prev {
				log.Print(msg)
				prev = msg
			}
			if android == 1024 && ios == 2048 && used == 3072 && revoked == 1 {
				if finish.IsZero() {
					finish = time.Now().Add(5 * time.Second)
				}
				if time.Now().After(finish) {
					log.Print("PASS pair accounting")
					return nil
				}
			}
		}
	})
}
