package control

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"time"

	"fastcat.local/platform/api"
	"github.com/jackc/pgx/v5"
)

var billingZone = time.FixedZone("UTC+8", 8*3600)

// Calendar time, six microsecond digits and five random digits as in FC-Board.
// Use the actual minute (PHP's "m" would repeat the month in this position).
func orderNumber(at time.Time) (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(90000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s%06d%05d", at.In(billingZone).Format("20060102150405"), at.Nanosecond()/1000, n.Int64()+10000), nil
}

func insertOrder(q *request, tx pgx.Tx, o *api.Order, req api.Checkout) error {
	hash := digest(req)
	for range 5 {
		number, err := orderNumber(time.Now())
		if err != nil {
			return err
		}
		tag, err := tx.Exec(q, `INSERT INTO orders(id,account_id,op_key,request_hash,quote,status,created,expires,order_no)
 VALUES($1,$2,$3,$4,$5,'pending',$6,$7,$8) ON CONFLICT(order_no) DO NOTHING`, o.ID, q.account, req.Key, hash, o.Quote, o.Created, o.Expires, number)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 1 {
			o.Number = number
			return nil
		}
	}
	return conflict
}
