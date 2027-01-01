import hashlib
import json
import sys
import unittest
from test_nodes import routed,normalize,Invalid

def metered():
    raw=routed()
    day=(raw['captured']+8*3600)//86400*86400-8*3600
    raw.update(v2_stat_user=[dict(user_id=1,server_rate='1.25',record_type='d',record_at=day,u=55,d=99)],
        traffic_barriers=[dict(node=10,cut=raw['captured'],queues_empty=True,pending=0,unconfirmed=0,
        applied=[dict(batch='old-batch-confirmed-123',rows={'1':[10,1]})])])
    return raw

class Traffic(unittest.TestCase):
    def test_receipt(self):
        data=normalize(metered())['traffic']
        self.assertEqual(data['history'][0]['rate_bp'],12500)
        self.assertEqual(data['barriers'][0]['applied'][0]['fingerprint'],
                         hashlib.sha256(b'{"1":[10,1]}').hexdigest())
    def test_bad_receipts(self):
        for rows in ({'0':[2,2]},{'01':[1,1]},{'1':[1,False]},{'1':[1,-1]},{'1':[1]}):
            raw=metered()
            raw['traffic_barriers'][0]['applied'][0]['rows']=rows
            with self.assertRaises(Invalid):
                normalize(raw)
    def test_history(self):
        for key,val in [('server_rate','0.00001'),('record_type','m'),('u',-1)]:
            raw=metered()
            raw['v2_stat_user'][0][key]=val
            with self.assertRaises(Invalid):
                normalize(raw)
if __name__=='__main__':
    if sys.argv[-1]=='--fixture':
        print(json.dumps(metered()))
    else:
        unittest.main(verbosity=2)
