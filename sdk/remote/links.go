package remote

type SiteLinks struct {
	Site    string `json:"site"`
	Privacy string `json:"privacy"`
	Terms   string `json:"terms"`
}

func (l SiteLinks) Valid() bool {
	for _, v := range []string{l.Site, l.Privacy, l.Terms} {
		if v != "" && (len(v) > 2048 || !secure(v, false)) {
			return false
		}
	}
	return true
}
