package control

import "testing"

func TestDirectCutoverSettlement(t *testing.T) {
	order := FCBoardOrder{ID: 10, Number: "legacy-10", Status: 3, User: 1, Inviter: 2, Amount: 1000, Rebate: 200}
	x := &FCBoardSnapshot{DataOnly: true, Community: &FCBoardCommunity{}, Finance: &FCBoardFinance{Orders: []FCBoardOrder{order}}, Users: []FCBoardUser{{ID: 1}, {ID: 2}}}
	check := func(n, blocked int) {
		t.Helper()
		var r FCBoardReport
		if len(settlementOrders(x, &r)) != n || len(r.Issues) != blocked {
			t.Fatalf("expected %d eligible and %d blocked, got %v", n, blocked, r.Issues)
		}
	}
	check(1, 0)
	x.Users[1].Deleted = 123
	check(0, 1)
	x.Users[1].Deleted = 0
	x.Community.Shares = []FCBoardShare{{Number: order.Number}}
	check(0, 1)
	x.Community.Shares = nil
	x.Finance.Entries = []FCBoardEntry{{Event: "commission_income", Order: 10}}
	check(0, 1)
	x.Finance.Entries = nil
	x.Finance.Orders[0].Actual = 20
	check(0, 1)
	x.Finance.Orders[0].RebateStatus = 2
	check(0, 0)
	x.Finance.Orders[0] = order
	x.DataOnly = false
	check(0, 0)
}
