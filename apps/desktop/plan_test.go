package main

import (
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/plantext"
	"testing"
)

func TestPlanDescription(t *testing.T) {
	a := &app{page: "store", lab: true}
	a.overview.Store = []api.CatalogItem{{Product: api.Product{Visible: true, Plan: "p", Description: "**100 GB**"}}}
	a.overview.PlanText = map[string][]plantext.Run{"p": plantext.Parse(a.overview.Store[0].Description)}
	for _, r := range a.store().rows {
		if r.kind == "planText" && r.text == "100 GB" && r.runs[0].Bold {
			return
		}
	}
	t.Fatal("formatted plan missing")
}
