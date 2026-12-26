//go:build fcplab

// Command drill is deliberately excluded from release builds.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"fastcat.local/platform/internal/cutover"
	"fastcat.local/platform/internal/rehearsal"
)

func main() {
	n := flag.Int("accounts", 100, "number of generated accounts, multiple of 20")
	example := flag.String("example", "", "write a new normalized sample file only, without connecting to PostgreSQL")
	flag.Parse()
	if *example != "" {
		if err := writeExample(*example, *n); err != nil {
			fmt.Fprintln(os.Stderr, "sample export:", err)
			os.Exit(1)
		}
		return
	}
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Minute)
	defer stop()
	for _, rollback := range []bool{true, false} {
		result, e := rehearsal.Run(ctx, os.Getenv("FCP_TEST_DB"), *n, rollback, rehearsal.Restore)
		if e != nil {
			fmt.Fprintln(os.Stderr, "drill:", e)
			os.Exit(1)
		}
		if e = json.NewEncoder(os.Stdout).Encode(result); e != nil {
			os.Exit(1)
		}
	}
}

func writeExample(path string, n int) error {
	data, _, err := rehearsal.Example(n)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	if _, _, err = cutover.Parse(raw); err != nil {
		return err
	}
	out, err := os.OpenFile(path, os.O_EXCL|os.O_WRONLY|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	_, err = out.Write(raw)
	return errors.Join(err, out.Sync(), out.Close())
}
