package cutover

import (
	"bufio"
	"encoding/json"
	"io"

	"fastcat.local/platform/internal/strictjson"
)

// VerifyReturn consumes normalized rows exported after the previous
// database has applied the adjustment ledger. Read back in old ID byte order.
func (e Evidence) VerifyReturn(r io.Reader) error {
	scan := bufio.NewScanner(r)
	scan.Buffer(make([]byte, 64<<10), MaxSize+1)
	return e.verifyRows(func() ([]byte, string, error) {
		if scan.Scan() {
			return scan.Bytes(), "", nil
		}
		if scan.Err() != nil {
			return nil, "", ErrMismatch
		}
		return nil, "", io.EOF
	})
}

// Use the same identity, ordering, money and traffic checks for the staged
// records and for the independent read-back. A row digest alone does not
// validate the column totals or the mapping on the receiving side.
func (e Evidence) verifyRows(next func() ([]byte, string, error)) error {
	if e.Owner != "paused" || !code.MatchString(e.Batch) || e.Wave < 1 || e.Wave > 100 || e.Count <= 0 || e.Count > 50000 {
		return ErrState
	}
	hashes := make([]string, 0, e.Count)
	var prior string
	var balance, commission, used int64
	for {
		raw, id, err := next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if len(hashes) >= e.Count {
			return ErrMismatch
		}
		parsed, err := strictjson.Value(raw, MaxSize)
		if err != nil {
			return ErrManifest
		}
		row, ok := parsed.(map[string]any)
		old, _ := row["old"].(string)
		if !ok || old <= prior || !code.MatchString(old) || id != "" && old != id || row["account"] != mapped("account", old) {
			return ErrMismatch
		}
		prior = old
		for _, col := range []struct {
			key   string
			total *int64
			limit int64
		}{
			{"balance", &balance, maxMoney}, {"commission", &commission, maxMoney}, {"used", &used, 1<<62 - used},
		} {
			val, ok := row[col.key].(json.Number)
			n, err := val.Int64()
			if !ok || err != nil || n < 0 || n > col.limit {
				return ErrMismatch
			}
			*col.total += n
		}
		hashes = append(hashes, fingerprint(row))
	}
	if len(hashes) != e.Count || e.Digest != fingerprint([]any{Format, e.Batch, e.Wave, hashes}) ||
		e.Balance != balance || e.Commission != commission || e.Traffic != used {
		return ErrMismatch
	}
	return nil
}
