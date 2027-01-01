import json
import sys
import unittest
from test_finance import finance_sample,normalize,Invalid

def routed():
    raw=finance_sample()
    raw.update(v2_server_v2node=[dict(id=10,name='Example',protocol='fcn-v4',parent_id=None,sort=10,
                host='old.invalid',port='443',group_id='["2"]',rate='1.25',show=1,tls_settings=None)],
               v2_node_entry_setting=[dict(server_type='v2node',server_id=10,delivery_mode='primary_only',
                client_visibility_mode='allowlist',check_url='https://probe.invalid',check_interval=60)],
               v2_node_entry_pool=[dict(id=i,server_type='v2node',server_id=10,priority=i,name=str(i),
                is_primary=i==1,host=str(i)+'.invalid',port=443,enabled=1) for i in [2,1]],
               v2_node_entry_client_policy=[dict(id=9,server_type='v2node',server_id=10,priority=1,
                enabled=1,client_family='FastCat',client_platform='iOS',min_version='3.9.0',
                max_version=None,user_agent=None,visibility='show',delivery_mode='auto_fallback',
                check_url='https://probe.invalid',check_interval=60)])
    return raw

class Nodes(unittest.TestCase):
    def test_priority(self):
        n=normalize(routed())['nodes'][0]
        self.assertEqual((n['rate_bp'],n['entries'][0]['host'],n['groups']),(12500,'1.invalid',[2]))
    def test_host(self):
        raw=routed()
        del raw['v2_node_entry_pool'][0]['host']
        with self.assertRaises(Invalid):
            normalize(raw)
    def test_trust(self):
        raw=routed()
        raw['v2_server_v2node'][0]['tls_settings']={'fcn_trust_mode':'spki'}
        with self.assertRaises(Invalid):
            normalize(raw)
if __name__=='__main__':
    if sys.argv[-1]=='--fixture':
        print(json.dumps(routed()))
    else:
        unittest.main(verbosity=2)
