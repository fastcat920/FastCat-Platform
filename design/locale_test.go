package design

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestNativeCatalog(t *testing.T) {
	catalog := English()
	params := regexp.MustCompile(`\{[0-9]+\}|%(?:\.[0-9]+)?[dsf%]`)
	for src, en := range catalog {
		if src == "" || en == "" || !slices.Equal(params.FindAllString(src, -1), params.FindAllString(en, -1)) {
			t.Errorf("placeholders %q -> %q", src, en)
		}
	}
	raw, _ := catalogs.ReadFile("i18n/client.en.json")
	decoder := json.NewDecoder(bytes.NewReader(raw))
	_, _ = decoder.Token()
	count := 0
	for decoder.More() {
		_, _ = decoder.Token()
		_, _ = decoder.Token()
		count++
	}
	if count != len(catalog) {
		t.Fatal("duplicate translations")
	}
	ref := regexp.MustCompile(`\btr\(("([^"\\]|\\.)*")`)
	for _, root := range []string{"../apps/apple", "../apps/android/src/main", "../apps/desktop"} {
		files := 0
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !slices.Contains([]string{".swift", ".kt", ".go"}, filepath.Ext(path)) || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			files++
			for _, m := range ref.FindAllSubmatch(data, -1) {
				key, err := strconv.Unquote(string(m[1]))
				if err != nil || catalog[key] == "" {
					t.Errorf("%s: unknown localized string %s", path, m[1])
				}
			}
			return nil
		})
		if err != nil || files == 0 {
			t.Fatal(root, err)
		}
	}
}

// Orders, coupons and withdrawals share the catalog. Checking placeholders
// alone cannot catch swapped labels for these mutually exclusive states.
func TestEnglishTransactionStates(t *testing.T) {
	catalog := English()
	for label, want := range map[string]string{
		"待支付": "Awaiting payment", "已支付": "Paid", "已取消": "Cancelled",
		"可使用": "Available", "已锁定": "Reserved", "已使用": "Used",
		"审核中": "Under review", "已通过": "Approved", "已退回": "Returned",
	} {
		if got := catalog[label]; got != want {
			t.Errorf("%q: got %q, want %q", label, got, want)
		}
	}
}
