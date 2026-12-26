// Package design shares the native user interface copy across hosts.
package design

import (
	"embed"
	"encoding/json"
)

//go:embed i18n/client.en.json
var catalogs embed.FS

func English() map[string]string {
	b, err := catalogs.ReadFile("i18n/client.en.json")
	if err != nil {
		panic(err)
	}
	var catalog map[string]string
	if err := json.Unmarshal(b, &catalog); err != nil {
		panic(err)
	}
	return catalog
}
