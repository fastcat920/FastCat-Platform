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

def mixed():
    raw=routed()
    raw['v2_server_v2node'][0].update(tls_settings={'server_name':'tls.invalid','tls_key':'never-import'},tags='["group"]')
    raw['v2_server_vmess']=[
        dict(id=10,name='Hidden',group_id='[]',show=0,rate='1',port=443,host='direct.invalid',
            network='ws',networkSettings='{"path":"/ws","headers":{"Host":"ws.invalid"}}',
            tls=1,tlsSettings={'serverName':'edge.invalid','private_key':'never-import'}),
        dict(id=11,name='Child',group_id=[2],show=1,rate='1',port=5001,host='relay.invalid',parent_id=10)]
    raw['v2_server_hysteria']=[dict(id=10,version=2,name='QUIC',group_id=[2],show=1,rate='2',
          port='443,5000-5100',host='udp.invalid',obfs_password='never-import',obfs='salamander')]
    raw['v2_node_entry_client_policy'][0]['enabled']=0
    raw['v2_node_entry_pool'][0]['enabled']=0
    return raw

class Nodes(unittest.TestCase):
    def test_priority(self):
        n=normalize(routed())['nodes'][0]
        self.assertEqual((n['rate_bp'],n['entries'][0]['host'],n['groups']),(12500,'1.invalid',[2]))
    def test_types_parents_secrets(self):
        raw=mixed()
        nodes=normalize(raw)['nodes']
        self.assertEqual([n['id'] for n in nodes],[10,2*2**32+10,2*2**32+11,6*2**32+10])
        self.assertNotIn('never-import',json.dumps(nodes))
        self.assertEqual(nodes[0]['tags'],['group'])
        self.assertTrue(nodes[0]['entries'][1]['disabled'] and nodes[0]['policies'][0]['disabled'])
        self.assertTrue(nodes[1]['hidden'] and nodes[1]['enabled'])
        self.assertEqual(nodes[2]['parent'],nodes[1]['id'])
        self.assertEqual(nodes[1]['options']['path'],'/ws')
        self.assertEqual(nodes[1]['sni'],'edge.invalid')
        self.assertEqual(nodes[3]['entries'][0]['ports'],'443,5000-5100')
    def test_frozen_hosts(self):
        raw=routed()
        item=raw['v2_node_entry_pool'][0]
        raw['entry_hosts']={str(item['id']):item.pop('host')}
        item['host_encrypted']='not-a-plain-address'
        self.assertEqual(normalize(raw)['nodes'][0]['entries'][1]['host'],'2.invalid')
        raw['entry_hosts']['999']='other.invalid'
        with self.assertRaises(Invalid): normalize(raw)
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
        print(json.dumps(mixed()))
    else:
        unittest.main(verbosity=2)
