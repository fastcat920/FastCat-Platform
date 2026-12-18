// Package racing selects one established connection and closes late arrivals.
package racing

import (
	"context"
	"errors"
	"time"
)

// First tries a bounded list in order, spacing new attempts by delay. A failed
// last in-flight attempt releases the next one immediately. Returning waits for
// losing attempts to release their resources. Every dial must honor its context.
func First[T any](ctx context.Context, targets []string, delay time.Duration, dial func(context.Context, string) (T, error), closeConn func(T)) (T, error) {
	var zero T
	if len(targets) == 0 {
		return zero, errors.New("no connection candidates")
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if len(targets) == 1 {
		return dial(ctx, targets[0])
	}
	if d, ok := ctx.Deadline(); ok {
		delay = min(delay, max(0, time.Until(d)/time.Duration(len(targets)+1)))
	}
	race, cancel := context.WithCancel(ctx)
	defer cancel()
	type outcome struct {
		value T
		err   error
	}
	results := make(chan outcome, len(targets))
	active, next := 0, 0
	launch := func() {
		addr := targets[next]
		next++
		active++
		go func() {
			value, err := dial(race, addr)
			results <- outcome{value, err}
		}()
	}
	launch()
	timer := time.NewTimer(delay)
	defer timer.Stop()
	var winner T
	var done bool
	var last error
	for active > 0 {
		select {
		case got := <-results:
			active--
			if got.err == nil {
				if done {
					closeConn(got.value)
					continue
				}
				winner = got.value
				done = true
				cancel()
				timer.Stop()
			} else if !done {
				last = got.err
				if active == 0 && next < len(targets) && race.Err() == nil {
					launch()
					timer.Reset(delay)
				}
			}
		case <-timer.C:
			if !done && next < len(targets) && race.Err() == nil {
				launch()
				timer.Reset(delay)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		if done {
			closeConn(winner)
		}
		return zero, err
	}
	if done {
		return winner, nil
	}
	return zero, last
}
