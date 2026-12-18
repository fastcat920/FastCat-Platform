package control

import (
	"crypto/sha256"
	"encoding/binary"
	"fastcat.local/platform/api"
)

type routeEntry struct {
	Address  string `json:"address"`
	Weight   int    `json:"weight"`
	Strategy string `json:"strategy"`
}

// Weighted selection is sticky per device and line so refreshes do not rotate
// the endpoint and invalidate an otherwise identical network document.
func assignEntrances(l *api.Line, device string, entries []routeEntry) {
	if len(entries) == 0 {
		return
	}
	strategy := entries[0].Strategy
	pick := 0
	if strategy == "weighted" {
		var total int
		for _, e := range entries {
			total += e.Weight
		}
		hash := sha256.Sum256([]byte(device + "\x00" + l.ID))
		target := int(binary.BigEndian.Uint64(hash[:8]) % uint64(max(total, 1)))
		for i, e := range entries {
			if target < e.Weight {
				pick = i
				break
			}
			target -= e.Weight
		}
	}
	l.Address = entries[pick].Address
	if len(entries) < 2 || strategy == "fixed" {
		return
	}
	choices := &api.Entrances{Race: strategy == "auto"}
	for i, e := range entries {
		if i != pick {
			choices.Fallback = append(choices.Fallback, e.Address)
		}
	}
	l.Entrances = choices
}
