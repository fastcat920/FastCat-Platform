import hashlib
import json
import sys
import unittest

from test_traffic import metered,normalize,Invalid

def logged_in():
    raw=metered()
    user=raw['v2_user'][0]
    def h(txt):
        return hashlib.sha256(txt.encode()).hexdigest()
    raw.update(
        dg_users=[dict(id='usr_demo',business_user_id=user['uuid'],email=user['email'],device_limit=None,device_limit_override=1)],
        dg_devices=[dict(id='dev_01',user_id='usr_demo',device_id_hash=h('device'),device_name='Test',
          platform='ios',app_version='3.9.0',os_version='18',status='active',last_seen_at=raw['captured']-4,last_login_at=raw['captured'],
          created_at=raw['captured']-5,revoked_at=None,last_ip='local-only')],
        dg_sessions=[dict(id='ses_01',user_id='usr_demo',device_id='dev_01',token_hash=h('session'),
            subscribe_token_hash=h('subscribe'),business_token_cipher='do-not-export',
            subscribe_token_cipher='do-not-export',status='active',expires_at=4102444800)])
    return raw

class Gateway(unittest.TestCase):
    def test_projection(self):
        scoped=normalize(logged_in())['gateway']
        text=json.dumps(scoped)
        for k in ['do-not-export','local-only','last_ip','cipher','usr_demo']:
            self.assertNotIn(k,text)
        self.assertEqual(scoped['users'][0]['device_limit_override'],1)
        self.assertEqual(scoped['devices'][0]['user_id'],1)
    def test_recent_login_keeps_device(self):
        raw=logged_in()
        self.assertEqual(normalize(raw)['gateway']['devices'][0]['last_seen_at'],raw['captured'])
        del raw['dg_devices'][0]['last_login_at']
        with self.assertRaises(KeyError):
            normalize(raw)
    def test_binding(self):
        for key,new in [('business_user_id','user@example.invalid'),('email','changed@example.invalid')]:
            raw=logged_in()
            raw['dg_users'][0][key]=new
            with self.assertRaises(Invalid):
                normalize(raw)
    def test_no_incomplete_input(self):
        raw=logged_in()
        del raw['dg_devices']
        with self.assertRaises(KeyError):
            normalize(raw)

if __name__=='__main__':
    if sys.argv[-1]=='--fixture':
        print(json.dumps(logged_in()))
    else:
        unittest.main(verbosity=2)
