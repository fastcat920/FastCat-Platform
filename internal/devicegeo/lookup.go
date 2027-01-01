package devicegeo

import (
	"errors"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"unicode"

	mmdb "github.com/oschwald/maxminddb-golang"
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

// Place deliberately has no IP address, coordinates, postcode or stable
// network identifier. City and network operator names are approximate.
type Place struct {
	Country  string `json:"country"`
	Region   string `json:"region"`
	RegionEN string `json:"region_en"`
	City     string `json:"city"`
	CityEN   string `json:"city_en"`
	ISP      string `json:"isp"`
	ISPEN    string `json:"isp_en"`
}
type Names struct {
	Names map[string]string `maxminddb:"names"`
}
type cityRecord struct {
	Country struct {
		Code string `maxminddb:"iso_code"`
	} `maxminddb:"country"`
	Subdivisions []Names `maxminddb:"subdivisions"`
	City         Names   `maxminddb:"city"`
}
type providerRecord struct {
	Name         string `maxminddb:"autonomous_system_organization"`
	ASN          uint   `maxminddb:"autonomous_system_number"`
	ISP          string `maxminddb:"isp"`
	Organization string `maxminddb:"organization"`
}

func clean(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 150 || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return ""
	}
	return s
}
func (n Names) labels() (string, string) {
	zh, en := clean(n.Names["zh-CN"]), clean(n.Names["en"])
	if zh == "" {
		zh = zhPlaces[strings.ToLower(en)]
	}
	if zh == "" {
		zh = en
	}
	if en == "" {
		en = zh
	}
	return zh, en
}
func provider(r providerRecord) (string, string) {
	name := clean(r.ISP)
	if name == "" {
		name = clean(r.Name)
	}
	if name == "" {
		name = clean(r.Organization)
	}
	n := strings.ToLower(name)
	switch {
	case r.ASN == 4134 || r.ASN == 4809 || strings.Contains(n, "chinanet") || strings.Contains(n, "china telecom"):
		return "中国电信", "China Telecom"
	case r.ASN == 4837 || r.ASN == 9929 || strings.Contains(n, "china unicom") || strings.Contains(n, "chinaunicom"):
		return "中国联通", "China Unicom"
	case r.ASN == 9808 || r.ASN == 56040 || strings.Contains(n, "china mobile") || strings.Contains(n, "chinamobile"):
		return "中国移动", "China Mobile"
	case r.ASN == 4538 || strings.Contains(n, "cernet"):
		return "中国教育网", "CERNET"
	}
	return name, name
}
func (p Place) Labels() (string, string) {
	country, e := language.ParseRegion(p.Country)
	if e != nil || !country.IsCountry() {
		return "", ""
	}
	return join(display.Chinese.Regions().Name(country), p.Region, p.City), join(display.English.Regions().Name(country), p.RegionEN, p.CityEN)
}
func join(items ...string) string {
	var result []string
	for _, s := range items {
		if s == "" || (len(result) > 0 && strings.EqualFold(result[len(result)-1], s)) {
			continue
		}
		result = append(result, s)
	}
	return strings.Join(result, " · ")
}

type pair struct{ city, asn *mmdb.Reader }

func (p pair) close() {
	if p.city != nil {
		p.city.Close()
	}
	if p.asn != nil {
		p.asn.Close()
	}
}
func open(dir string) (pair, error) {
	c, e := mmdb.Open(filepath.Join(dir, "city.mmdb"))
	if e != nil {
		return pair{}, e
	}
	a, e := mmdb.Open(filepath.Join(dir, "asn.mmdb"))
	if e != nil {
		c.Close()
		return pair{}, e
	}
	x := pair{c, a}
	kind := strings.ToLower(a.Metadata.DatabaseType)
	if c.Metadata.IPVersion != 6 || a.Metadata.IPVersion != 6 || !strings.Contains(strings.ToLower(c.Metadata.DatabaseType), "city") || !(strings.Contains(kind, "asn") || strings.Contains(kind, "isp")) {
		x.close()
		return pair{}, errors.New("expected IPv4/IPv6 City and ASN or ISP databases")
	}
	return x, nil
}

type Store struct {
	mu       sync.RWMutex
	db       pair
	revision string
}

func (s *Store) switchTo(db pair, revision string) {
	s.mu.Lock()
	old := s.db
	s.revision, s.db = revision, db
	s.mu.Unlock()
	old.close()
}
func (s *Store) Close()           { s.switchTo(pair{}, "") }
func (s *Store) Revision() string { s.mu.RLock(); defer s.mu.RUnlock(); return s.revision }
func (s *Store) Lookup(ip netip.Addr) (Place, bool) {
	if !Public(ip) {
		return Place{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db.city == nil {
		return Place{}, false
	}
	var c cityRecord
	var a providerRecord
	if s.db.city.Lookup(ip.Unmap().AsSlice(), &c) != nil || s.db.asn.Lookup(ip.Unmap().AsSlice(), &a) != nil {
		return Place{}, false
	}
	p := Place{Country: c.Country.Code}
	if len(c.Subdivisions) > 0 {
		p.Region, p.RegionEN = c.Subdivisions[0].labels()
	}
	p.City, p.CityEN = c.City.labels()
	p.ISP, p.ISPEN = provider(a)
	if region, e := language.ParseRegion(p.Country); e != nil || !region.IsCountry() {
		p.Country = ""
	}
	return p, p.Country != "" || p.ISP != ""
}

// DB-IP Lite can supply only English place names. Prefer localized names from
// the installed database. Preserve the original spelling for other cities.
var zhPlaces = map[string]string{
	"beijing": "北京", "shanghai": "上海", "tianjin": "天津", "chongqing": "重庆", "guangdong": "广东", "guangxi": "广西", "fujian": "福建", "jiangsu": "江苏", "zhejiang": "浙江", "anhui": "安徽", "jiangxi": "江西", "shandong": "山东", "henan": "河南", "hubei": "湖北", "hunan": "湖南", "sichuan": "四川", "hainan": "海南", "guizhou": "贵州", "yunnan": "云南", "hebei": "河北", "shanxi": "山西", "shaanxi": "陕西", "liaoning": "辽宁", "jilin": "吉林", "heilongjiang": "黑龙江", "gansu": "甘肃", "qinghai": "青海", "xinjiang": "新疆", "ningxia": "宁夏", "inner mongolia": "内蒙古", "tibet": "西藏", "xizang": "西藏", "hong kong": "香港", "macau": "澳门", "macao": "澳门", "taiwan": "台湾",
	"shenzhen": "深圳", "guangzhou": "广州", "dongguan": "东莞", "foshan": "佛山", "hangzhou": "杭州", "nanjing": "南京", "wuhan": "武汉", "chengdu": "成都", "xiamen": "厦门", "changsha": "长沙", "suzhou": "苏州", "zhengzhou": "郑州", "fuzhou": "福州", "jinan": "济南", "ningbo": "宁波", "xian": "西安", "xi'an": "西安", "qingdao": "青岛", "kunming": "昆明", "taipei": "台北", "tokyo": "东京", "osaka": "大阪", "singapore": "新加坡", "seoul": "首尔", "los angeles": "洛杉矶", "san jose": "圣何塞",
}

// Resolver supports read-only server access and isolated tests.
type Resolver interface {
	Lookup(netip.Addr) (Place, bool)
	Revision() string
}
