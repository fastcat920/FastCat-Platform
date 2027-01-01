package control

import (
	"bufio"
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestFCBoardCalendarBoundaries(t *testing.T) {
	d := func(v string) int64 {
		x, e := time.ParseInLocation("2006-01-02", v, fcZone)
		if e != nil {
			t.Fatal(e)
		}
		return x.Unix()
	}
	now := d("2026-01-31")
	end := d("2026-12-31")
	feb := d("2026-02-28")
	if fcNext(now, end, 1, 0) != feb || fcNext(feb, end, 1, 0) != d("2026-03-31") ||
		fcNext(now, d("2026-03-25"), 1, 0) != d("2026-02-25") || fcNext(feb, d("2026-03-25")+3600, 1, 0) != 0 || fcNext(now, end, 0, d("2026-02-10")) != d("2026-03-01") ||
		fcNext(now, end, 2, 0) != 0 || fcNext(now, fcPermanent, 0, 0) != 0 || fcNext(now, d("2028-02-29"), 4, 0) != feb {
		t.Fatal("legacy reset calendar drift")
	}
}
func TestFCBoardPHPReference(t *testing.T) {
	path := os.Getenv("FCBOARD_PHP_GOLDEN")
	if path == "" {
		t.Skip("run tests/migration/periods.php in the isolated workspace")
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	n := 0
	for scanner.Scan() {
		var v [7]int64
		if err = json.Unmarshal(scanner.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		if got := fcNext(v[0], v[1], int(v[2]), v[3]); got != v[4] {
			t.Fatalf("%v got %d", v, got)
		}
		c := fcCalendar{int(v[2]), v[3]}
		until, hold, e := c.advance(v[0], v[1])
		if until != v[5] || hold != v[6] || (e != nil) != (until == 0) {
			t.Fatalf("%v got %d %d %v", v, until, hold, e)
		}
		n++
	}
	if scanner.Err() != nil || n != 441 {
		t.Fatal("missing reference cases", n, scanner.Err())
	}
	t.Log("verified calendar and early renewal cases", n)
}
