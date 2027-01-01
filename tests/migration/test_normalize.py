import json
from pathlib import Path
import sys
import unittest

sys.path.insert(0,str(Path(__file__).resolve().parents[2]/'tools/fcboard'))
from normalize import normalize, unique, Invalid

def sample():
    return {'source':'source1','captured':1700000000,
            'v2_user':[{'id':1,'email':'user@example.invalid','created_at':1699000000,
              'uuid':'00000000-0000-4000-8000-000000000001','token':'old-demo-not-a-secret',
              'deleted_at':None,'is_staff':0,'is_admin':0,'banned':0,'password':'unknown-format',
              'password_algo':None,'password_salt':None}],
            'verified_sessions':[]}

class Normalization(unittest.TestCase):
    def test_flags(self):
        raw=sample()
        raw['v2_user'][0]['banned']='0'
        with self.assertRaises(Invalid):
            normalize(raw)
    def test_omit_personal(self):
        raw=sample()
        self.assertNotIn('old-demo',json.dumps(normalize(raw)))
        raw['v2_user'][0]['deleted_at']=1699999999
        self.assertEqual(normalize(raw)['users'][0]['email'],'')
    def test_unverified(self):
        raw=sample()
        raw['verified_sessions']=[{'verified':0}]
        with self.assertRaises(Invalid):
            normalize(raw)
    def test_duplicate(self):
        with self.assertRaises(Invalid):
            json.loads('{"id":1,"id":2}',object_pairs_hook=unique)
if __name__=='__main__':
    if sys.argv[-1]=='--fixture':
        print(json.dumps(sample()))
    else:
        unittest.main(verbosity=2)
