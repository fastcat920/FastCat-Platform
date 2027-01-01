import unittest
import json
import sys
from test_gateway import logged_in,normalize,Invalid

def connected():
    raw=logged_in()
    raw['v2_user'][0]['invite_user_id']=None
    t=raw['captured']
    raw.update(
        referral_terms=[dict(user_id=1,member_bp=500,referral_bp=1000,all_orders=True)],
        v2_invite_code=[dict(id=1,user_id=1,code='Ua11bBxx',status=0,pv=10,created_at=t-10)],
        v2_commission_log=[],v2_referral_reward=[],
        v2_coupon_template=[dict(id=1,name='Welcome',discount_type='percent',discount_value=15,first_order_only=0,
             enabled=1,stackable=0,plan_ids='[5]',periods='["month_price"]')],
        v2_user_coupon=[dict(id=1,user_id=1,template_id=1,status='available',starts_at=t-5,expires_at=t+50000,order_id=None,created_at=t-5)],
        v2_giftcard=[dict(id=1,code='GiftCard00009999',name='Example',type=1,value=300,plan_id=None,started_at=t-10,
              ended_at=t+50000,created_at=t-20,limit_use=1,used_user_ids='[]')],
        v2_giftcard_redemption=[],
        v2_notice=[dict(id=91,title='公告',title_en='Notice',content='状态',content_en='Status',show=1,
              img_url=None,tags=None,created_at=t-90,updated_at=t-80)],
        v2_knowledge=[dict(id=91,title='使用指南',title_en='Help',body='内容',body_en='Help body',show=1,language='zh-CN',
              category='常见问题',category_en='FAQ',sort=10,created_at=t-50,updated_at=t-45)],
        v2_ticket=[dict(id=1,user_id=1,level=1,status=1,reply_status=0,subject='Issue',created_at=t-20,updated_at=t)],
        v2_ticket_message=[dict(id=9,ticket_id=1,user_id=1,message='Resolved',created_at=t-20,updated_at=t-15)])
    return raw

class Community(unittest.TestCase):
    def test_obligations(self):
        g=normalize(connected())['community']
        self.assertEqual(g['tickets'][0]['message'][0]['message'],'Resolved')
        self.assertEqual(g['coupons'][0]['periods'],['month_price'])
        self.assertTrue(g['cards'][0]['supported'])
        self.assertNotIn('GiftCard00009999',json.dumps(g))
        self.assertEqual(g['cards'][0]['suffix'],'9999')
        self.assertEqual(len(g['articles']),2)
    def test_incomplete(self):
        for k in ['v2_ticket','v2_commission_log','v2_coupon_template','v2_giftcard_redemption']:
            raw=connected()
            del raw[k]
            with self.assertRaises(KeyError):
                normalize(raw)
    def test_user_terms(self):
        raw=connected()
        raw['referral_terms']=[]
        with self.assertRaises(Invalid):
            normalize(raw)
    def test_orphan(self):
        raw=connected()
        raw['v2_ticket_message'][0]['ticket_id']=2
        with self.assertRaises(KeyError):
            normalize(raw)

if __name__=='__main__':
    if sys.argv[-1]=='--fixture':
        print(json.dumps(connected()))
    else:
        unittest.main(verbosity=2)
