package control

import (
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/pricing"
	"github.com/jackc/pgx/v5"
	"time"
)

const catalogFields = `SELECT p.config,l.name,l.device_limit,l.quota,l.bandwidth_mbps FROM products p JOIN plans l ON p.plan_id=l.id
 WHERE (p.config->>'visible')::boolean`

// One read snapshot covers the entire catalog. No per-product or per-period
// SQL and no checkout credentials, reservations or ledger entries.
func (s *Server) catalog(q *request) (any, error) { return s.catalogFor(q, nil) }
func (s *Server) catalogFor(q *request, destinations map[string][]api.CouponOption) (any, error) {
	var products []api.CatalogItem
	err := pgx.BeginTxFunc(q, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		return fillPersonalCatalog(q, tx, destinations, time.Now().Unix(), &products)
	})
	return products, err
}
func fillPersonalCatalog(q *request, tx pgx.Tx, destinations map[string][]api.CouponOption, now int64, out *[]api.CatalogItem) error {
	var products []api.CatalogItem
	defer func() { *out = products }()
	st, err := customerStatus(q, tx)
	if err != nil {
		return err
	}
	rows, err := tx.Query(q, catalogFields+" OR p.plan_id=$1 ORDER BY l.display_rank,l.quota,l.id", st.Plan)
	if err != nil {
		return err
	}
	products, err = pgx.CollectRows(rows, catalogRow)
	if err != nil || len(products) == 0 {
		return err
	}
	pol, err := queryPolicy(q, tx, "")
	if err != nil {
		return err
	}
	st.Policy = &pol
	st.Promotions, err = activePromotions(q, tx, q.account, now, false)
	if err != nil {
		return err
	}
	var count int
	if err = tx.QueryRow(q, "SELECT count(*) FROM active_devices WHERE account_id=$1", q.account).Scan(&count); err != nil {
		return err
	}
	coupons, err := customerCoupons(q, tx, now)
	if err != nil {
		return err
	}
	st.Coupons = pricing.PrepareCoupons(coupons)
	var basis *changeBasis
	for _, p := range products {
		if p.Plan != st.Plan {
			basis, err = loadChangeBasis(q, tx, st, now, now, "")
			if err != nil {
				return err
			}
			break
		}
	}
	for i, p := range products {
		user := st
		if err = basis.apply(&user, p); err != nil {
			code := "unavailable"
			if why, ok := err.(api.Error); ok {
				code = why.Code
			}
			products[i].Offer = &api.StoreOffer{Periods: []api.PeriodEstimate{}, Blocked: code}
			continue
		}
		products[i].Offer = pricing.Estimate(user, p, count, now)
		if destinations != nil && (p.Plan == st.Plan || count <= p.Devices) {
			for k, v := range pricing.CouponOptions(user, p, now) {
				destinations[k] = append(destinations[k], v...)
			}
		}
	}
	return nil
}

// Only the published sale description and current public price cross the
// anonymous boundary. Exclude internal restrictions and planned campaigns.
func (s *Server) publicCatalog(q *request) (any, error) {
	rows, err := s.DB.Query(q, catalogFields+" ORDER BY l.display_rank,l.quota,l.id")
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, catalogRow)
	if err != nil {
		return nil, err
	}
	summary := make([]api.PublicPlan, 0, len(items))
	now := time.Now().Unix()
	rules, err := activePromotions(q, s.DB, "", now, false)
	if err != nil {
		return nil, err
	}
	for _, p := range items {
		offer := pricing.Estimate(pricing.Status{Promotions: rules}, p, 0, now)
		if len(offer.Periods) == 0 {
			continue
		}
		summary = append(summary, api.PublicPlan{Plan: p.Plan, Name: p.Name, Devices: p.Devices, Bandwidth: p.Bandwidth, Quota: p.Quota, NameEN: p.NameEN, Description: p.Description, DescriptionEN: p.DescriptionEN, Offer: *offer})
	}
	return summary, nil
}
