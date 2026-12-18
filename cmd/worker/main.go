// Command worker processes the control-plane outbox and operational alerts.
// Optional provisioning uses a dedicated broker, never a provider account key.
package main

import (
	"context"
	"encoding/hex"
	"errors"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"fastcat.local/platform/internal/operations"
	"github.com/jackc/pgx/v5/pgxpool"
)

func run(ctx context.Context) error {
	dsn := os.Getenv("FCP_DB")
	if dsn == "" {
		return errors.New("FCP_DB missing")
	}
	budget, e := operations.Budget(os.Getenv("FCP_MONTHLY_BUDGET"))
	if e != nil {
		return e
	}
	pool, e := pgxpool.New(ctx, dsn)
	if e != nil {
		return errors.New("database settings")
	}
	defer pool.Close()
	w := operations.Worker{DB: pool, Delivery: operations.Mailbox{DB: pool}, MonthlyBudget: budget}
	if catalog, endpoint, token := os.Getenv("FCP_CLOUD_OFFERS"), os.Getenv("FCP_CLOUD_URL"), os.Getenv("FCP_CLOUD_TOKEN"); catalog != "" || endpoint != "" || token != "" {
		offers, err := operations.ReadCatalog(catalog)
		if err != nil || token == os.Getenv("FCP_NOTIFY_KEY") {
			return errors.New("invalid cloud settings")
		}
		w.Cloud, err = operations.NewBroker(endpoint, token, offers, nil)
		if err != nil {
			return err
		}
	}
	if address := os.Getenv("FCP_NOTIFY_URL"); address != "" || os.Getenv("FCP_NOTIFY_KEY") != "" {
		k, e := hex.DecodeString(os.Getenv("FCP_NOTIFY_KEY"))
		if e != nil {
			return errors.New("notification key")
		}
		h, e := operations.NewWebhook(address, k, nil)
		if e != nil {
			return e
		}
		w.Delivery = h
	}
	for ctx.Err() == nil {
		if err := w.Run(ctx); err != nil && ctx.Err() == nil {
			log.Printf("worker cycle interrupted (%T), retrying", err)
			select {
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
			}
		}
	}
	return nil
}
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if e := run(ctx); e != nil {
		log.Fatal(e)
	}
}
