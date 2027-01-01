package control

// Only data-only cutovers may settle unpaid direct commissions. The original
// order remains immutable. Negative IDs distinguish generated receipts from
// positive legacy commission-log IDs within each source.
func pendingCommission(o FCBoardOrder) bool {
	return o.RebateStatus == 1 || (o.Status == 3 || o.Status == 4) && o.RebateStatus == 0 && (o.Rebate > 0 || o.Actual > 0)
}

func settlementOrders(x *FCBoardSnapshot, report *FCBoardReport) []FCBoardOrder {
	if !x.DataOnly {
		return nil
	}
	logged := map[string]bool{}
	posted := map[int64]bool{}
	active := map[int64]bool{}
	for _, u := range x.Users {
		active[u.ID] = u.Deleted == 0 && !u.Banned
	}
	for _, s := range x.Community.Shares {
		logged[s.Number] = true
	}
	for _, v := range x.Finance.Entries {
		if v.Event == "commission_income" || v.Event == "referral_reward" {
			if v.Number != "" {
				logged[v.Number] = true
			}
			if v.Order > 0 {
				posted[v.Order] = true
			}
		}
	}
	var result []FCBoardOrder
	for _, o := range x.Finance.Orders {
		if !pendingCommission(o) {
			continue
		}
		if o.Status != 3 && o.Status != 4 || o.Actual != 0 || o.Rebate <= 0 || o.Rebate > o.Amount || !active[o.Inviter] || o.Inviter == o.User || posted[o.ID] || logged[o.Number] {
			report.issue(o.ID, "commission_needs_review")
			continue
		}
		result = append(result, o)
	}
	return result
}

func (job *fcImport) settleDirect() error {
	if !job.data.DataOnly {
		return nil
	}
	r := job.report
	for _, o := range settlementOrders(job.data, r) {
		var after int64
		if r.Commission > fcMaxValue-o.Rebate {
			r.issue(o.ID, "commission_overflow")
			return nil
		}
		uid := job.accounts[o.Inviter]
		if err := job.tx.QueryRow(job, `UPDATE accounts SET commission=commission+$2 WHERE id=$1 RETURNING commission`, uid, o.Rebate).Scan(&after); err != nil {
			return err
		}
		if _, err := job.tx.Exec(job, `INSERT INTO money_ledger(account_id,pocket,delta,after_value,event,reference,created) VALUES($1,'commission',$2,$3,'history_direct_commission',$4,$5)`, uid, o.Rebate, after, o.Number, job.data.Captured); err != nil {
			return err
		}
		tag, err := job.tx.Exec(job, `INSERT INTO imported_reward_history(source,legacy_id,order_id,buyer,payee,basis,net,settled)
 SELECT source,-legacy_id,order_id,$3,$4,$5,$6,$7 FROM fcboard_orders WHERE source=$1 AND legacy_id=$2`, job.data.Source, o.ID, job.accounts[o.User], uid, o.Amount, o.Rebate, job.data.Captured)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			r.issue(o.ID, "commission_order_missing")
			return nil
		}
		r.Commission += o.Rebate
		r.SettlementCents += o.Rebate
		r.Settlements++
	}
	return nil
}
