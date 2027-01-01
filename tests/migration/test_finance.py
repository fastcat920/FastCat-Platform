import sys
import json
import unittest
from test_rights import entitled, normalize
from normalize import Invalid

def finance_sample():
    raw=entitled()
    raw['v2_user'][0].update(balance=1500,commission_balance=200)
    raw['policy']['currency']='CNY'
    raw['opening_balances']=[dict(user_id=1,balance=1700,commission=200)]
    raw['v2_order']=[dict(id=10,user_id=1,plan_id=5,type=2,trade_no='2026121512000012345610123',
        period='month_price',total_amount=1080,balance_amount=200,discount_amount=0,
        handling_amount=2,status=3,commission_status=0,commission_balance=0,
        callback_no='mock_ref',payment_id=4,surplus_amount=None,surplus_order_ids='[]',refund_amount=None,
        actual_commission_balance=None,invite_user_id=None,coupon_discount_amount=0,flash_sale_discount_amount=0,
        created_at=1699999910,updated_at=1699999920,paid_at=1699999920)]
    raw['v2_balance_ledger']=[dict(id=1,user_id=1,source_key='order:10',type='payment',order_id=10,
        amount=-200,status='completed',trade_no=raw['v2_order'][0]['trade_no'],
        created_at=1699999910,balance_before=1700,balance_after=1500)]
    raw['v2_commission_ledger']=[]
    return raw

class Money(unittest.TestCase):
    def test_amounts(self):
        v=normalize(finance_sample())['finance']
        self.assertEqual(v['entries'][0]['amount'],-200)
        self.assertEqual(v['wallets'][0]['balance'],1500)
        self.assertEqual(v['orders'][0]['handling_amount'],2)
    def test_minor_units(self):
        raw=finance_sample()
        raw['v2_order'][0]['total_amount']=10.80
        with self.assertRaises(Invalid):
            normalize(raw)
    def test_orphan(self):
        raw=finance_sample()
        raw['opening_balances']=[]
        with self.assertRaises(Invalid):
            normalize(raw)
    def test_links(self):
        raw=finance_sample()
        raw['v2_order'][0]['surplus_order_ids']='["1"]'
        with self.assertRaises(Invalid):
            normalize(raw)
if __name__=='__main__':
    if sys.argv[-1]=='--fixture':
        print(json.dumps(finance_sample()))
    else:
        unittest.main(verbosity=2)
