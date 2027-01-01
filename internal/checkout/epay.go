package checkout

import (
	"crypto/hmac"
	"crypto/md5" // Required by the merchant's EPay V1 wire format only.
	"encoding/hex"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const EPayNotify = "/v1/payments/epay/notify"

type EPay struct {
	URL    string `json:"url"`
	PID    string `json:"pid"`
	Key    string `json:"key"`
	Type   string `json:"type"`
	Origin string `json:"origin"`
}

var (
	pidPattern    = regexp.MustCompile(`^[0-9]{1,32}$`)
	amountPattern = regexp.MustCompile(`^[0-9]{1,12}(\.[0-9]{1,2})?$`)
	orderPattern  = regexp.MustCompile(`^[a-f0-9]{32}$`)
	refPattern    = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
)

func ValidMerchantNumber(v string) bool { return orderPattern.MatchString(v) }

func (c *EPay) Validate() bool {
	c.URL = strings.TrimSuffix(strings.TrimRight(c.URL, "/"), "/submit.php")
	c.Origin = strings.TrimRight(c.Origin, "/")
	for _, addr := range []string{c.URL, c.Origin} {
		u, e := url.Parse(addr)
		if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.String() != addr || len(addr) > 300 || strings.ContainsAny(addr, " &#?\\\t\r\n%") || addr == c.Origin && u.Path != "" {
			return false
		}
	}
	switch c.Type {
	case "", "alipay", "wxpay", "qqpay":
	default:
		return false
	}
	return pidPattern.MatchString(c.PID) && len(c.Key) > 0 && len(c.Key) <= 256 && strings.TrimSpace(c.Key) == c.Key
}

func (c EPay) sign(v url.Values) string {
	keys := make([]string, 0, len(v))
	for k := range v {
		if k != "sign" && k != "sign_type" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+v.Get(k))
	}
	return fmt.Sprintf("%x", md5.Sum([]byte(strings.Join(parts, "&")+c.Key)))
}

func (c EPay) Link(number string, cents int64) string {
	v := url.Values{"pid": {c.PID}, "name": {number}, "out_trade_no": {number},
		"money":      {fmt.Sprintf("%d.%02d", cents/100, cents%100)},
		"notify_url": {c.Origin + EPayNotify}, "return_url": {c.Origin + "/v1/payments/epay/return"}}
	if c.Type != "" {
		v.Set("type", c.Type)
	}
	v.Set("sign", c.sign(v))
	v.Set("sign_type", "MD5")
	return c.URL + "/submit.php?" + v.Encode()
}

func (c EPay) Verify(v url.Values) (int64, bool) {
	return c.verify(v, ValidMerchantNumber(v.Get("out_trade_no")))
}

// VerifyFCBoard only verifies the historical 25-digit numbers produced by
// FC-Board Helper::generateOrderNo. It cannot settle a native checkout.
func (c EPay) VerifyFCBoard(v url.Values) (int64, bool) {
	number := v.Get("out_trade_no")
	return c.verify(v, len(number) == 25 && pidPattern.MatchString(number))
}
func (c EPay) verify(v url.Values, numberOK bool) (int64, bool) {
	for k, items := range v {
		if len(items) != 1 || !refPattern.MatchString(k) || strings.ContainsAny(items[0], "&\\\x00\r\n") {
			return 0, false
		}
	}
	sig, err := hex.DecodeString(v.Get("sign"))
	expected, _ := hex.DecodeString(c.sign(v))
	if err != nil || !hmac.Equal(expected, sig) || !strings.EqualFold(v.Get("sign_type"), "MD5") ||
		v.Get("pid") != c.PID || v.Get("trade_status") != "TRADE_SUCCESS" ||
		c.Type != "" && v.Get("type") != c.Type ||
		!numberOK || !refPattern.MatchString(v.Get("trade_no")) ||
		strings.HasPrefix(v.Get("trade_no"), "internal-") ||
		v.Has("currency") && v.Get("currency") != "CNY" || !amountPattern.MatchString(v.Get("money")) {
		return 0, false
	}
	yuan, fraction, _ := strings.Cut(v.Get("money"), ".")
	amount, err := strconv.ParseInt(yuan+(fraction + "00")[:2], 10, 64)
	return amount, err == nil && amount > 0
}
