import gzip
import json
import unittest
from test_handoff import rehearsal
from upload import mysql,postgres,convert,EXTRA


class Upload(unittest.TestCase):
    def test_sql(self):
        panel="""CREATE TABLE `v2_user` (
          `id` int,
          `email` varchar(32)
        ) ENGINE=InnoDB;
        INSERT INTO `v2_user` VALUES (1,'a,;b'),(2,'he''llo');
        """
        self.assertEqual(mysql(panel)['v2_user'][1]['email'],"he'llo")
        self.assertRaises(ValueError,mysql,panel+"INSERT INTO `v2_user` VALUES (1,now());")
        device="COPY public.dg_users (id, device_limit, created_at) FROM stdin;\nu1\t2\t2024-01-01 00:00:00+00\n\\.\n"
        self.assertEqual(postgres(device)['dg_users'][0]['created_at'],1704067200)
        self.assertRaises(ValueError,postgres,device[:-3])
        self.assertIn('v2_plan',convert(gzip.compress(panel.encode()),device.encode(),b'')['missing'])

    def test_stream_limits(self):
        from unittest.mock import patch
        import upload
        panel = b"CREATE TABLE `v2_user` (\n`id` int\n);\n"
        pg = b"COPY public.dg_users (id) FROM stdin;\n1\n\\.\n"
        with patch.object(upload, 'SQL_LIMIT', len(pg)):
            self.assertIn('missing', convert(panel, gzip.compress(pg), b''))
            self.assertRaises(OverflowError, convert, panel, gzip.compress(pg+b' '), b'')
        self.assertRaises(EOFError, convert, panel, gzip.compress(pg)[:-4], b'')

    def test_review(self):
        raw = rehearsal()
        raw['controls'] = raw.pop('handoff')['control']
        raw['v2_user'][0].update(referral_level_id=4, discount=2, commission_type=2)
        raw['v2_referral_setting'] = [dict(enabled=1,base_commission_rate=8)]
        raw['v2_referral_level'] = [dict(id=4,enabled=1,member_discount=5,commission_rate=12)]
        panel, devices, _ = (s.encode() for s in dumps(raw))
        counts = convert(panel,devices,b'')['review']
        review = dict(counts=counts,captured=raw['captured'],reset=1,rate=10,all_orders=True,
                      frozen=True,settled=True,no_replay=True,checked=True)
        def submit(**patch):
            return convert(panel,devices,json.dumps({'review':{**review,**patch}}).encode())
        for field in ('frozen','settled','no_replay','checked'):
            self.assertRaises(ValueError,submit,**{field:False})
        self.assertIn('blocked',submit(counts={**counts,'balance':'0'}))
        self.assertIn('blocked',convert(panel+b'\n',devices,json.dumps({'review':review}).encode()))
        snapshot = submit()['snapshot']
        self.assertEqual(snapshot['sessions'],[])
        self.assertEqual(snapshot['finance']['wallets'][0]['initial_balance'],1700)
        term = snapshot['community']['terms'][0]
        self.assertEqual((term['member_bp'],term['referral_bp'],term['all_orders']),(500,1200,False))

    def test_data_only_unsettled(self):
        from upload import assemble, GATEWAY
        raw = rehearsal()
        panel = {k:v for k,v in raw.items() if k.startswith('v2_')}
        devices = {k:[] for k in GATEWAY}
        panel['v2_balance_ledger'][0].update(balance_before=None,balance_after=None)
        panel['v2_commission_ledger'] = [dict(type='withdrawal',status='pending')]
        for status in ('pending','processing'):
            panel['v2_commission_ledger'][0]['status'] = status
            counts = assemble(panel.copy(),devices,{},['a','b'],True)['review']
            self.assertEqual(counts['pending_withdrawals'],'1')
            self.assertIn('blocked',assemble(panel.copy(),devices,{'review':dict(counts=counts,settled=True)},['a','b'],True))

    def test_encrypted_entries(self):
        raw = rehearsal()
        raw['controls'] = raw.pop('handoff')['control']
        hosts = {str(r['id']):r.pop('host') for r in raw['v2_node_entry_pool']}
        panel, devices, _ = (s.encode() for s in dumps(raw))
        counts = convert(panel,devices,b'')['review']
        self.assertEqual(counts['missing_hosts'],str(len(hosts)))
        def submit(values):
            review = dict(counts=counts,captured=raw['captured'],reset=1,rate=10,all_orders=True,
                          frozen=True,settled=True,no_replay=True,checked=True,
                          addresses=dict(entry_hosts=values))
            return convert(panel,devices,json.dumps(dict(review=review)).encode())
        self.assertIn('blocked',submit({}))
        self.assertIn('blocked',submit({**hosts,'999999':'bad.invalid'}))
        self.assertIn('snapshot',submit(hosts))

    def test_both(self):
        raw=rehearsal()
        raw['controls']=raw.pop('handoff')['control']
        files=[json.dumps({k:v for k,v in raw.items() if k.startswith(prefix)}).encode()
               for prefix in ('v2_', 'dg_')]
        extra=json.dumps({k:raw[k] for k in EXTRA}).encode()
        self.assertTrue(convert(*files,extra)['snapshot']['handoff']['direct_groups'])
        self.assertRaises(ValueError,convert,*files[::-1],extra)
        parsed=convert(*(s.encode() for s in dumps(raw)))
        self.assertEqual(parsed,convert(*files,extra))





def dumps(raw):
    import datetime
    def literal(v):
        if v is None:
            return 'NULL'
        if isinstance(v, int):
            return str(int(v))
        if isinstance(v, (list,dict)):
            v=json.dumps(v)
        return "'" + str(v).replace("\\","\\\\").replace("'","''").replace("\n","\\n")+"'"
    def field(k,v):
        if v is None:
            return r'\N'
        if k.endswith('_at') and isinstance(v,int):
            return datetime.datetime.fromtimestamp(v,datetime.timezone.utc).isoformat()
        return str(v).replace("\\","\\\\").replace("\t","\\t").replace("\n","\\n")
    sql,pg=[],[]
    for name,rows in raw.items():
        if name.startswith('v2_'):
            cols=list(rows[0]) if rows else ['id']
            sql.append(f'CREATE TABLE `{name}` (\n'+',\n'.join(f'`{c}` TEXT' for c in cols)+'\n);')
            for row in rows:
                sql.append(f'INSERT INTO `{name}` VALUES ('+','.join(literal(row[c]) for c in cols)+');')
        if name.startswith('dg_'):
            cols=list(rows[0]) if rows else ['id']
            pg.append(f'COPY public.{name} ('+', '.join(cols)+') FROM stdin;')
            for row in rows:
                pg.append('\t'.join(field(c,row[c]) for c in cols))
            pg.append(r'\.')
    return ['\n'.join(sql),'\n'.join(pg),json.dumps({k:raw[k] for k in EXTRA})]

if __name__=='__main__':
    unittest.main()
