import sys
import json
import unittest
from test_normalize import sample, normalize

def entitled():
    raw=sample()
    raw.update(policy={'timezone':'Asia/Shanghai','reset_traffic_method':1},
               v2_server_group=[{'id':2,'name':'测试组'}],v2_plan=[{
                  'id':5,'name':'基础','name_en':'Basic','group_id':2,'content':'说明','content_en':None,
                  'sort':None,'transfer_enable':120,'speed_limit':10,'device_limit':2,'show':1,'renew':1,
                  'month_price':1280,'quarter_price':None,'half_year_price':6400,'year_price':None,
                  'two_year_price':None,'three_year_price':None,'reset_traffic_method':None,
                  'onetime_price':None,'capacity_limit':None}])
    raw['v2_user'][0].update(group_id=2,plan_id=5,u=140,d=1024,transfer_enable=120<<30,
        device_limit=None,speed_limit=15,expired_at=1732000000,traffic_reset_not_before=None)
    return raw
class Rights(unittest.TestCase):
    def test_units(self):
        r=normalize(entitled())['rights']
        self.assertEqual(r['members'][0]['quota'],120<<30)
        self.assertEqual(r['members'][0]['devices'],0)
        self.assertEqual(r['plans'][0]['gib'],120)
        self.assertEqual(r['plans'][0]['prices'][1],dict(months=6,amount=6400))
    def test_missing_policy(self):
        raw=entitled()
        del raw['policy']
        with self.assertRaises(KeyError):
            normalize(raw)
    def test_guest(self):
        raw=entitled()
        raw['v2_user'][0].update(plan_id=None,group_id=None,expired_at=0,transfer_enable=0)
        self.assertEqual(normalize(raw)['rights']['members'][0]['plan'],0)
if __name__=='__main__':
    if sys.argv[-1]=='--fixture':
        print(json.dumps(entitled()))
    else:
        unittest.main(verbosity=2)
