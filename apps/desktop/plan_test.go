package main

import (
	"fastcat.local/platform/api"
	"fastcat.local/platform/sdk/plantext"
	"slices"
	"strings"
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

func TestPlanFeaturesAndOtherCampaign(t *testing.T) {
	a := &app{page: "store", lab: true}
	offer := &api.StoreOffer{Periods: []api.PeriodEstimate{
		{Months: 1, Total: 1900}, {Months: 3, Total: 4730, Campaign: "Lab Renewal"},
	}}
	a.overview.Store = []api.CatalogItem{{
		Product: api.Product{Plan: "pair", Visible: true}, Offer: offer, Quota: 100 << 30, Devices: 12,
	}}
	var values, actions []string
	for _, r := range a.store().rows {
		if r.kind == "metric" {
			values = append(values, r.value)
		}
		if r.id != "" {
			actions = append(actions, r.id)
		}
	}
	if !slices.Equal(values, []string{"100 GB", tr("不限速"), strings.ReplaceAll(tr("{0} 台"), "{0}", "12")}) || speedLabel(150) != "150 Mbps" {
		t.Fatal(values)
	}
	if !slices.Equal(actions, []string{"offer:3:pair", "purchase:pair"}) {
		t.Fatal(actions)
	}
	offer.Blocked = "unavailable"
	for _, r := range a.store().rows {
		if r.id == "purchase:pair" || r.id == "offer:3:pair" {
			t.Fatal("blocked plan exposed a purchase action")
		}
	}
}
