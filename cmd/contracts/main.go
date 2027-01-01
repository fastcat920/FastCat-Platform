// Command contracts checks or regenerates TypeScript from the actual Go wire types.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"reflect"
	"strings"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/control"
)

var entities = []any{
	api.AssistDevice{}, api.AssistCheck{}, api.AssistLog{}, api.AssistReport{}, api.AssistFinding{}, api.AssistTask{}, api.AssistGrant{}, api.AssistEvent{}, api.AssistState{},
	api.AIRecord{}, api.AIProvider{}, api.AIModel{}, api.AIAgent{}, api.DialogueSettings{}, api.AIUsage{}, api.AIAnswer{}, api.KnowledgeCollection{}, api.KnowledgeDocument{}, api.KnowledgeMatch{},
	api.AgentReceipt{}, api.MaintenanceInput{}, api.MaintenancePlan{}, api.MaintenanceTarget{}, api.MaintenanceRecord{}, api.MachineSample{}, api.LinkSample{}, api.RouteLink{}, api.RouteCheck{}, api.EntrySessions{}, api.EntryTraffic{}, api.ServiceStats{}, api.EntranceProbe{}, api.RouteReport{}, api.BoardRoute{}, api.EgressPolicy{}, api.EgressRule{}, api.RouteRef{}, api.BatchRoutes{}, api.BatchRoutesPlan{}, api.LineGroup{}, api.GroupPublication{}, api.GroupPreview{}, api.GroupReview{}, api.GroupChange{}, api.GroupBatchPreview{}, api.GroupLayout{}, api.GroupImpact{}, api.FrontPool{}, api.PoolSync{}, api.FrontMember{}, api.Entrances{}, api.RouteSwitch{}, api.PathEvent{}, api.PathWatch{}, api.PathSummary{}, api.RolePool{}, api.RouteVariant{}, api.PoolRollout{}, api.RelayHop{}, api.RouteInput{}, api.RoutePlan{}, api.RouteNode{}, api.RouteApproval{}, api.RouteJob{}, api.ServiceSlot{},
	api.ForwardRule{}, api.MachineInput{}, api.Machine{}, api.MachineInfo{}, api.MachineTicket{}, api.MachineOnboarding{}, api.MachineArchive{}, api.MachineService{}, api.MachineChange{},
	api.ReferralOptions{}, api.ReferralPolicy{}, api.Promoter{}, api.InvitationLink{}, api.ReferralOverview{}, api.PromoterEdit{}, api.RewardRecord{}, api.MarketingInbox{}, api.MarketingMessage{}, api.MarketingRead{}, api.CouponOption{}, api.Bonus{}, api.OfferScope{}, api.Promotion{}, api.PromotionRow{}, api.GiftOffer{}, api.GiftBatch{}, api.GiftBatchWrite{}, api.GiftExport{}, api.GiftPreview{}, api.GiftRedeem{}, api.GiftCardRecord{}, api.QuotePreview{}, api.CouponTemplate{}, api.CouponTemplateRow{}, api.TemplateRef{}, api.CouponBatch{}, api.BatchReview{}, api.BatchApproval{}, api.BatchReceipt{}, api.RefundReview{}, api.RefundDecision{}, api.CashRow{}, api.CashStatement{}, api.Variance{}, api.Reconciliation{},
	api.PlanCoverage{}, api.PlanLine{}, api.PlanLinesChange{}, api.PlanName{}, api.LineSettings{}, api.ManagedLine{}, api.NetworkInventory{}, api.LegacyAgentRef{}, api.LegacyLineRef{}, api.LegacyRemoval{}, api.LegacyConfirmation{}, api.DeploymentRevision{}, api.ReleasePreview{}, api.MemberInfo{}, api.MemberFilter{}, api.MemberPage{}, api.IdentityRequest{}, api.IdentityProof{}, api.CloseAccount{}, api.MemberAction{}, api.Registration{}, api.RecentOrder{}, api.MemberActivity{}, api.OperationalCounts{}, api.Avatar{}, api.Invitation{}, api.Deployment{}, api.Path{}, api.Line{}, api.Provision{},
	api.Plan{}, api.Account{}, api.Device{}, api.DeviceTrendQuery{}, api.DeviceTrendPoint{}, api.DeviceTrends{}, api.DeviceStatsFilter{}, api.DeviceStats{}, api.DeviceStatsRow{}, api.DeviceDistribution{}, api.Login{}, api.Session{}, api.Discount{}, api.Campaign{}, api.Price{}, api.Product{}, api.PeriodEstimate{}, api.StoreOffer{}, api.PublicPlan{}, api.InviteRow{}, api.InvitePage{}, api.InviteQuery{}, api.CatalogItem{}, api.Coupon{}, api.WalletCoupon{}, api.Cart{}, api.ChangeDetail{}, api.OrderPolicy{}, api.Quote{}, api.Checkout{}, api.Order{}, api.Wallet{}, api.Entry{}, api.Withdrawal{}, api.Benefits{}, control.Summary{}, api.FleetMember{}, api.Observation{}, api.PathHealth{}, api.HopHealth{}, api.PlanSummary{}, api.WebOverview{}, api.AccountLookup{}, api.Staff{}, api.StaffAuth{}, api.StaffWrite{}, api.StaffRoles{}, api.Audit{}, api.Thread{}, api.ChatPost{}, api.ChatMessage{}, api.ChatPhoto{}, api.DraftRequest{}, api.Suggestion{}, api.ChatCursor{}, api.ChatPage{}, api.ChatRead{}, api.Consent{}, api.ServiceReport{}, api.Article{}, api.Suggest{},
	api.ResourceSpec{}, api.ResourceRequest{}, api.ResourceJob{}, api.Confirmation{}, api.ResourceLink{}, api.CloudOffer{}, api.CloudOverview{}, api.CloudAccount{}, api.HostExpense{}, api.Inventory{}, api.MirrorReceipt{}, api.InventoryChange{}, api.InventoryPreview{}, api.CostItem{}, api.CostPeriod{}, api.Alert{}, api.ResourceEvent{}, api.Notice{}, api.PublishConfig{}, api.ReleaseTarget{}, api.Publication{}, api.Registry{}, api.WebArtifact{}, api.WebDownload{}, api.WebCheck{},
}

func kind(t reflect.Type) string {
	if t == reflect.TypeOf(json.RawMessage{}) {
		return "unknown"
	}
	switch t.Kind() {
	case reflect.Map:
		return "Record<string, " + kind(t.Elem()) + ">"
	case reflect.Pointer:
		return kind(t.Elem())
	case reflect.String:
		return "string"
	case reflect.Float64, reflect.Int, reflect.Int32, reflect.Int64, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "number"
	case reflect.Bool:
		return "boolean"
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return "string"
		}
		return kind(t.Elem()) + "[]"
	case reflect.Struct:
		return t.Name()
	default:
		panic("unsupported " + t.String())
	}
}
func write(b *bytes.Buffer, t reflect.Type) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag, opt, _ := strings.Cut(f.Tag.Get("json"), ",")
		if f.Anonymous && tag == "" {
			write(b, f.Type)
			continue
		}
		if tag == "-" {
			continue
		}
		if tag == "" || f.PkgPath != "" {
			panic(t.Name() + "." + f.Name + " needs JSON name")
		}
		if strings.Contains(opt, "omitempty") || strings.Contains(opt, "omitzero") {
			tag += "?"
		}
		fmt.Fprintf(b, "  %s: %s\n", tag, kind(f.Type))
	}
}
func main() {
	check := flag.Bool("check", false, "verify checked-in definitions")
	flag.Parse()
	const path = "apps/web/src/contracts.ts"
	var b bytes.Buffer
	fmt.Fprintln(&b, "// Generated by go run ./cmd/contracts. Do not edit.")
	for _, entity := range entities {
		t := reflect.TypeOf(entity)
		fmt.Fprintf(&b, "export interface %s {\n", t.Name())
		write(&b, t)
		fmt.Fprintln(&b, "}")
	}
	if *check {
		old, e := os.ReadFile(path)
		if e != nil || !bytes.Equal(old, b.Bytes()) {
			log.Fatal("web contracts changed: run go run ./cmd/contracts")
		}
		return
	}
	if e := os.MkdirAll("apps/web/src", 0755); e != nil {
		log.Fatal(e)
	}
	if e := os.WriteFile(path, b.Bytes(), 0644); e != nil {
		log.Fatal(e)
	}
}
