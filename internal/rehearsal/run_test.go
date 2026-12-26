package rehearsal

import (
	"os"
	"testing"
)

func TestRollback(t *testing.T) {
	dsn := os.Getenv("FCP_TEST_DB")
	if dsn == "" {
		t.Skip("isolated loopback database only")
	}
	result, e := Run(t.Context(), dsn, 100, true, nil)
	if e != nil {
		t.Fatal(e)
	}
	if result.Returned != 100 || result.Archived != 0 || result.Final.Changed != 3 || result.Final.Traffic-result.Initial.Traffic != 9369 || result.Wire != 9216 || result.Suspended != 1 {
		t.Fatal("return reconciliation")
	}
	t.Logf("%+v", result)
}
