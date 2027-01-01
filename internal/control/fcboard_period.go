package control

import (
	"context"
	"errors"
	"fastcat.local/platform/internal/pricing"
	"github.com/jackc/pgx/v5"
	"time"
)

// The legacy reset cron uses Shanghai calendar dates, not UTC durations.
// The migration contract accepts modern epochs only. Shanghai has observed
// UTC+8 throughout this interval. Avoid a runtime dependency on tzdata.
var fcZone = time.FixedZone("Asia/Shanghai", 8*3600)

const fcPermanent int64 = 253402271999 // 9999-12-31 23:59:59 local time

func fcDay(year int, month time.Month, day int) time.Time {
	end := time.Date(year, month+1, 0, 0, 0, 0, 0, fcZone)
	return time.Date(year, month, min(day, end.Day()), 0, 0, 0, 0, fcZone)
}
func fcShift(t time.Time, months int) time.Time {
	d := fcDay(t.Year(), t.Month()+time.Month(months), t.Day())
	return d.Add(time.Duration(t.Hour()*3600+t.Minute()*60+t.Second()) * time.Second)
}
func fcBoundary(after, expiry time.Time, method int) time.Time {
	year, month, day := after.Year(), after.Month(), 1
	if method == 1 || method == 4 {
		day = expiry.Day()
	}
	if method == 3 {
		month = time.January
	}
	if method == 4 {
		month = expiry.Month()
	}
	d := fcDay(year, month, day)
	if d.After(after) {
		return d
	}
	if method >= 3 {
		return fcDay(year+1, month, day)
	}
	return fcDay(year, month+1, day)
}

// A zero boundary disables the timer. The cron's hold condition also applies
// to method 1. A contradictory active hold is rejected during preflight.
func fcNext(after, expires int64, method int, hold int64) int64 {
	if method < 0 || method > 4 || method == 2 || expires == fcPermanent || after >= expires || hold >= expires {
		return 0
	}
	pivot := time.Unix(max(after, hold-1), 0).In(fcZone)
	at := fcBoundary(pivot, time.Unix(expires, 0).In(fcZone), method).Unix()
	if at >= expires || method == 1 && expires-at <= 25*86400 {
		return 0
	}
	return at
}

type fcCalendar struct {
	Method int
	Hold   int64
}

func readCalendar(ctx context.Context, tx pgx.Tx, uid string) (*fcCalendar, error) {
	var c fcCalendar
	err := tx.QueryRow(ctx, "SELECT method,not_before FROM subscription_calendars WHERE account_id=$1", uid).Scan(&c.Method, &c.Hold)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &c, err
}

// Preserve previously consumed cycles. A manual advance is not available
// for non-expiring or non-resetting entitlements.
func (c fcCalendar) advance(now, expires int64) (int64, int64, error) {
	if expires <= now || expires == fcPermanent || c.Method == 2 {
		return 0, 0, pricing.Unavailable
	}
	t := time.Unix(now, 0).In(fcZone)
	expiry := time.Unix(expires, 0).In(fcZone)
	first := fcBoundary(t, expiry, c.Method)
	if c.Method == 1 {
		n := (expiry.Year()-first.Year())*12 + int(expiry.Month()-first.Month())
		if n < 1 {
			return 0, 0, pricing.Unavailable
		}
		return fcShift(t, n).Unix(), 0, nil
	}
	second := fcBoundary(first, expiry, c.Method)
	if expiry.Before(second) {
		return 0, 0, pricing.Unavailable
	}
	deduct := first.Unix() - now
	hold := time.Unix(second.Unix()-deduct, 0).In(fcZone)
	return expires - deduct, max(first.AddDate(0, 0, 1).Unix(), fcDay(hold.Year(), hold.Month(), hold.Day()).Unix()), nil
}
