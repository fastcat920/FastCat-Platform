"""Read-only conversion of mysqldump data and pg_dump plain COPY records."""
import datetime
import gzip
import hashlib
import io
import itertools
import json
import re
import sys
import time
from normalize import integer, flag, NODE_KINDS

from normalize import MAX_BYTES, unique, COMMUNITY, FINANCIAL, TRAFFIC, NETWORK, GATEWAY, OPTIONAL_NETWORK
from line_review import direct

SETTINGS = {"v2_referral_level","v2_referral_setting"}
TABLES = {k for k in COMMUNITY | FINANCIAL | TRAFFIC | NETWORK if k.startswith('v2_')}
TABLES.update(('v2_user', 'v2_plan', 'v2_server_group'))
EXTRA = {'source', 'captured', 'controls', 'verified_sessions', 'opening_balances',
         'traffic_barriers', 'referral_terms', 'policy'}
ESC = {'n':'\n','t':'\t','r':'\r','b':'\b','0':'\0','Z':'\x1a','f':'\f','v':'\v'}
TOKEN = re.compile(r"""\s*(NULL|[-+]?\d+(?:\.\d+)?|'(?:[^'\\]|\\.|'')*')\s*([,)])""",re.I)


def ensure(condition):
    if not condition:
        raise ValueError('unsupported dump')


SQL_LIMIT = 2 << 30
UPLOAD_LIMIT = 256 << 20
LINE_LIMIT = 16 << 20


class Frame(io.RawIOBase):
    """Expose exactly one length-prefixed input, without reading the next."""
    def __init__(self, stream, size):
        self.stream, self.remaining = stream, size
        self.digest = hashlib.sha256()

    def readable(self):
        return True

    def readinto(self, buf):
        if not self.remaining:
            return 0
        n = self.stream.readinto(memoryview(buf)[:self.remaining])
        ensure(n)
        self.digest.update(memoryview(buf)[:n])
        self.remaining -= n
        return n


def lines(stream):
    remaining = SQL_LIMIT
    first = True
    while True:
        limit = MAX_BYTES if first else LINE_LIMIT
        raw = stream.readline(min(remaining, limit) + 1)
        if not raw:
            return
        if len(raw) > remaining or len(raw) > limit:
            raise OverflowError
        remaining -= len(raw)
        decoded = raw.decode('utf-8-sig' if first else 'utf-8')
        if len(raw) > LINE_LIMIT and not decoded.lstrip().startswith('{'):
            raise OverflowError
        yield decoded
        first = False


def parse_file(data, parser):
    src = io.BufferedReader(io.BytesIO(data) if isinstance(data, bytes) else data)
    stream = gzip.GzipFile(fileobj=src) if src.peek(2).startswith(b'\x1f\x8b') else src
    records = lines(stream)
    for line in records:
        if not line.strip():
            continue
        if parser and not line.lstrip().startswith('{'):
            return parser(itertools.chain([line], records))
        head = line.encode()
        rest = stream.read(MAX_BYTES - len(head) + 1)
        if len(head) + len(rest) > MAX_BYTES:
            raise OverflowError
        return json.loads(head + rest, object_pairs_hook=unique)
    raise ValueError('empty backup')


def mysql(data):
    result, columns = {}, {}
    current = None
    for line in (io.StringIO(data) if isinstance(data, str) else data):
        line = line.strip()
        if not line or line.startswith(('--', '#')):
            continue
        if current:
            if line.startswith(')'):
                current = None
            elif line.startswith('`'):
                columns[current].append(line.split('`')[1])
            continue
        create = re.match(r'CREATE TABLE (?:IF NOT EXISTS )?`(\w+)`\s*\($',line,re.I)
        if create:
            current = create[1]
            ensure(current not in columns)
            columns[current] = []
            if current in TABLES|OPTIONAL_NETWORK|SETTINGS:
                result[current] = []
            continue
        match = re.match(r'INSERT INTO `(\w+)`\s*(?:\(([^()]*)\)\s*)?VALUES\s*',line,re.I)
        if not match:
            ensure(not re.match(r'(INSERT|REPLACE|UPDATE|DELETE|LOAD|ALTER TABLE .* ADD COLUMN)\b',line,re.I))
            continue
        table = match[1]
        if table not in TABLES|OPTIONAL_NETWORK|SETTINGS:
            continue
        fields = columns.get(table) if not match[2] else [s.strip(' `') for s in match[2].split(',')]
        ensure(fields and len(fields)==len(set(fields)))
        rows = result.setdefault(table, [])
        pos = match.end()
        while True:
            ensure(line[pos]=='(')
            pos+=1
            values=[]
            while True:
                token = TOKEN.match(line,pos)
                ensure(token)
                val=token[1]
                if val[0]=="'":
                    val=re.sub(r"\\(.)|''",lambda m: ESC.get(m[1],m[1]) if m[1] else "'",val[1:-1])
                elif val.upper()=='NULL':
                    val=None
                elif '.' not in val:
                    val=int(val)
                values.append(val)
                pos=token.end()
                if token[2]==')':
                    break
            ensure(len(fields)==len(values))
            rows.append(dict(zip(fields,values)))
            if line[pos:pos+1]==';':
                ensure(pos+1==len(line))
                break
            ensure(line[pos]==',')
            pos+=1
            while line[pos].isspace():
                pos+=1
    ensure(not current and 'v2_user' in result)
    return result


def postgres(data):
    result={}
    lines=iter(io.StringIO(data) if isinstance(data, str) else data)
    for line in lines:
        if not line.startswith('COPY '):
            continue
        match=re.fullmatch(r'COPY (?:public\.)?(\w+) \(([^()]*)\) FROM stdin;',line.strip())
        ensure(match)
        table=match[1]
        fields=[s.strip() for s in match[2].split(',')]
        ensure(len(set(fields))==len(fields))
        if table in GATEWAY:
            ensure(table not in result)
            result[table]=[]
        for line in lines:
            if line.rstrip('\r\n')==r'\.':
                break
            if table not in GATEWAY:
                continue
            vals=line.rstrip('\r\n').split('\t')
            ensure(len(fields)==len(vals))
            row={}
            for k,val in zip(fields,vals):
                if k.startswith(('last_ip','business_token','business_sub','subscribe_token_cipher','user_agent')):
                    continue
                if val==r'\N':
                    row[k]=None
                    continue
                v=re.sub(r'\\(.)',lambda m: ESC.get(m[1],m[1]),val)
                if k in ('device_limit','device_limit_override'):
                    v=int(v)
                elif k in ('last_login_at','last_seen_at','created_at','revoked_at','expires_at'):
                    v=re.sub(r'([+-]\d{2})$',r'\1:00',v)
                    dt=datetime.datetime.fromisoformat(v)
                    ensure(dt.tzinfo is not None)
                    v=int(dt.timestamp())
                row[k]=v
            result[table].append(row)
        else:
            raise ValueError('truncated COPY')
    ensure('dg_users' in result)
    return result


def convert(panel,devices,extra):
    return assemble(parse_file(panel, mysql), parse_file(devices, postgres),
                    parse_file(extra, None) if extra else {},
                    [hashlib.sha256(data).hexdigest() for data in (panel,devices)])


def review_counts(old, dg):
    users = old['v2_user']
    values = {key:len(rows) for key,rows in {**old,**dg}.items()}
    for field in ('balance','commission_balance','u','d'):
        values[field] = sum(integer(u,field) for u in users)
    values['nodes'] = sum(len(old.get('v2_server_'+kind,[])) for kind in NODE_KINDS)
    values['avatars'] = sum(1 for u in users if u.get('avatar_path') and not u.get('deleted_at'))
    values['max_member_id'] = max((integer(u,'id') for u in users),default=0)
    return {key:str(value) for key,value in values.items()}


def openings(old):
    # Start with the first completed posting's before-value. The Go importer
    # independently replays all entries and compares the final wallet.
    result = {u['id']:dict(user_id=u['id'], balance=u['balance'],
                          commission=u['commission_balance']) for u in old['v2_user']}
    for pocket in ('balance','commission'):
        seen = set()
        for row in sorted(old['v2_'+pocket+'_ledger'],key=lambda r:(r['created_at'],r['id'])):
            uid = row['user_id']
            if row['status'] == 'completed' and uid not in seen:
                result[uid][pocket] = integer(row,'balance_before')
                seen.add(uid)
    return list(result.values())


def terms(old, settings, cut, review):
    levels = {r['id']:r for r in settings.get('v2_referral_level',[]) if flag(r,'enabled')}
    initial = max((r for r in levels.values() if r.get('required_invites') == 0
                   and r.get('required_revenue') == 0),key=lambda r:(r['sort'],r['id']), default=None)
    configs = settings.get('v2_referral_setting',[])
    ensure(len(configs) <= 1)
    enabled = flag(configs[0],'enabled') if configs else 'v2_referral_setting' in settings
    base = configs[0]['base_commission_rate'] if configs and enabled else review['rate']
    result = []
    for u in old['v2_user']:
        level = levels.get(u.get('referral_level_id'))
        if u.get('referral_level_expires_at') and u['referral_level_expires_at'] <= cut:
            level = None
        if not u.get('referral_level_id') and 'referral_level_id' in u:
            level = initial
        discount = max(u.get('discount') or 0, level['member_discount'] if level else 0)
        rate = (level['commission_rate'] if level else base) if enabled else (u.get('commission_rate') or base)
        mode = u.get('commission_type',0)
        ensure(mode in (0,1,2) and 0 <= discount <= 100 and 0 <= rate <= 100)
        result.append(dict(user_id=u['id'],member_bp=discount*100,referral_bp=rate*100,
                           all_orders=mode == 1 if mode else review['all_orders']))
    return result


def automatic(old, dg, settings, review, hashes, data_only=False):
    from totals import measure
    counts = review_counts(old,dg)
    counts.update(panel_sha256=hashes[0],devices_sha256=hashes[1])
    pool = old['v2_node_entry_pool']
    if data_only:
        counts['data_only']='1'
        counts['pending_withdrawals']=str(sum(1 for key in ('v2_balance_ledger','v2_commission_ledger')
            for row in old[key] if row['type']=='withdrawal' and row['status'] in ('pending','processing')))
        counts['pending_postings']=str(sum(1 for key in ('v2_balance_ledger','v2_commission_ledger')
            for row in old[key] if row['status'] in ('pending','processing')))
    required = {str(r['id']) for r in pool if not r.get('host')}
    counts['missing_hosts'] = str(len(required))
    if not review:
        return dict(review=counts)
    if data_only and int(counts['pending_postings']):
        return dict(blocked='有未结清流水（含提现 %s 笔），请在旧系统处理后重新导出备份。' % counts['pending_withdrawals'])
    supplemental = review.get('addresses', {})
    if not isinstance(supplemental,dict) or set(supplemental)-{'entry_hosts'}:
        return dict(blocked='请选择旧面板导出的入口地址清单，不能上传密钥或完整冻结资料。')
    hosts = supplemental.get('entry_hosts', {})
    if (not isinstance(hosts,dict) or not required <= hosts.keys() <= {str(r['id']) for r in pool}
            or any(not isinstance(v,str) or not v.strip() for v in hosts.values())
            or any(r.get('host') and hosts.get(str(r['id']),r['host']) != r['host'] for r in pool)):
        return dict(blocked='入口地址缺失或与备份不一致，请核对同一停写时间的入口清单。')
    cut = integer(review,'captured')
    if not 0 < cut <= int(time.time()):
        return dict(blocked='请填写实际停写时间，不能晚于服务器当前时间。')
    if review['counts'] != counts:
        return dict(blocked='备份与初检结果不一致，请重新选择文件。')
    ensure(all(review[k] is True for k in ('frozen','settled','checked')))
    ensure(data_only or review['no_replay'] is True)
    ensure(integer(review,'reset') in (0,1,2,4) and integer(review,'rate') <= 100
           and type(review['all_orders']) is bool)
    # Only a hard cutover with no old batches capable of replay is eligible.
    barriers = [dict(node_type=kind,node=n['id'],cut=cut,pending=0,unconfirmed=0,
                     queues_empty=True,applied=[]) for kind in NODE_KINDS
                for n in old.get('v2_server_'+kind,[])]
    raw = dict(**old,**dg,entry_hosts=hosts,source='fcboard-dual-'+str(cut),captured=cut,
               policy=dict(timezone='Asia/Shanghai',currency='CNY',reset_traffic_method=review['reset']),
               opening_balances=([dict(user_id=u['id'],balance=u['balance'],commission=u['commission_balance'])
                   for u in old['v2_user']] if data_only else openings(old)),verified_sessions=[],traffic_barriers=barriers,
               referral_terms=terms(old,settings,cut,review))
    if data_only:
        raw['source']='fcboard-data-'+str(cut)
        for user in raw['v2_user']:
            user['token']=None
        controls=measure(raw)
        for key in NETWORK:
            raw.pop(key,None)
        from normalize import normalize
        snapshot=normalize(raw)
        snapshot['data_only']=True
        snapshot['handoff']=dict(source=raw['source'],captured=cut,direct_groups=True,groups=[],control=controls)
        return dict(snapshot=snapshot)
    return dict(snapshot=direct(raw,measure(raw)))


def assemble(old, dg, info, hashes, data_only=False):
    if data_only:
        ensure(not info or set(info)=={'review'})
        for key in OPTIONAL_NETWORK:
            old.pop(key,None)
        for key in NETWORK:
            old[key]=[]
        dg['dg_sessions']=[]
    settings = {k:old.pop(k) for k in SETTINGS if k in old}
    if not info or set(info) == {'review'}:
        ensure(set(old)<=TABLES|OPTIONAL_NETWORK and set(dg)<=GATEWAY)
        missing = sorted((TABLES-set(old))|(GATEWAY-set(dg)))
        if missing:
            return dict(missing=missing, counts={k:len(v) for k,v in {**old,**dg}.items()})
        return automatic(old,dg,settings,info.get('review'),hashes,data_only)

    ensure(set(old)<=TABLES|OPTIONAL_NETWORK and set(dg)<=GATEWAY and set(info)<=EXTRA|{'entry_hosts'})
    missing=sorted((TABLES-set(old))|(GATEWAY-set(dg))|(EXTRA-set(info)))
    if missing:
        return dict(missing=missing, counts={k:len(v) for k,v in {**old,**dg}.items()})
    controls=info.pop('controls')
    return dict(snapshot=direct({**old,**dg,**info},controls))


def main(data_only=False):
    inputs=[]
    hashes=[]
    for parser in (mysql, postgres, None):
        header = sys.stdin.buffer.read(4)
        ensure(len(header) == 4)
        size = int.from_bytes(header, 'big')
        ensure(size <= UPLOAD_LIMIT)
        frame = Frame(sys.stdin.buffer, size)
        if data_only and parser is postgres and not size:
            inputs.append({key:[] for key in GATEWAY})
        else:
            inputs.append({} if not parser and not size else parse_file(frame, parser))
        ensure(frame.remaining == 0)
        hashes.append(frame.digest.hexdigest())
    json.dump(assemble(*inputs,hashes,data_only),sys.stdout,allow_nan=False,separators=(',',':'))


if __name__=='__main__':
    main()
