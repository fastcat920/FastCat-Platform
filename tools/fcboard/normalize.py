#!/usr/bin/env python3
"""Normalize an offline FCBoard row export on stdin. Sensitive output only on stdout."""
import hashlib
import json
import re
import sys
from community import COMMUNITY,project

MAX_BYTES=64*1024*1024
class Invalid(Exception):
    pass

def unique(pairs):
    fields={}
    for k,v in pairs:
        if k in fields:
            raise Invalid('duplicate key')
        fields[k]=v
    return fields

def integer(row,key):
    v=row[key]
    if type(v) is not int or not 0<=v<2**63:
        raise Invalid('expected nonnegative integer '+key)
    return v

def flag(row,key):
    v=row[key]
    if type(v) not in (bool,int) or v not in (0,1):
        raise Invalid('invalid flag '+key)
    return bool(v)

def number_or(row,key,default=0):
    return default if row[key] is None else integer(row,key)

def rights(raw):
    plans=[]
    groups=[{'id':integer(g,'id'),'name':g['name']} for g in raw['v2_server_group']]
    for p in raw['v2_plan']:
        prices=[]
        for months,field in [(1,'month'),(3,'quarter'),(6,'half_year'),(12,'year'),(24,'two_year'),(36,'three_year')]:
            if p[field+'_price'] is not None:
                prices.append({'months':months,'amount':integer(p,field+'_price')})
        plans.append({'id':integer(p,'id'),'group':integer(p,'group_id'),'name':p['name'],
              'english':p['name_en'] or '','description':p['content'] or '',
              'description_en':p['content_en'] or '','rank':number_or(p,'sort'),
              'gib':integer(p,'transfer_enable'),'devices':number_or(p,'device_limit'),
              'speed':number_or(p,'speed_limit'),'reset':number_or(p,'reset_traffic_method',None),
              'prices':prices,'one_time':number_or(p,'onetime_price',None),
              'capacity':number_or(p,'capacity_limit',None),
              'visible':flag(p,'show'),'renewable':flag(p,'renew')})
    members=[]
    for u in raw['v2_user']:
        members.append({'user_id':integer(u,'id'),'plan':number_or(u,'plan_id'),
              'group':number_or(u,'group_id'),'quota':integer(u,'transfer_enable'),
              'upload':integer(u,'u'),'download':integer(u,'d'),'devices':number_or(u,'device_limit'),
              'speed':number_or(u,'speed_limit'),'expires':number_or(u,'expired_at',None),
              'hold':number_or(u,'traffic_reset_not_before'),
              'independent':flag(u,'independent') if 'independent' in u else False})
    policy=raw['policy']
    return {'zone':policy['timezone'],'default_reset':integer(policy,'reset_traffic_method'),
         'groups':sorted(groups,key=lambda g:g['id']),'plans':sorted(plans,key=lambda p:p['id']),
         'members':sorted(members,key=lambda u:u['user_id'])}

def finance(raw):
    orders=[]
    for row in raw['v2_order']:
        o={field:integer(row,field) for field in
           ('id','user_id','plan_id','status','type','total_amount','commission_status',
            'commission_balance','created_at','updated_at')}
        for key in ('handling_amount','payment_id','discount_amount','coupon_discount_amount',
                    'flash_sale_discount_amount','surplus_amount','refund_amount','balance_amount',
                    'invite_user_id','actual_commission_balance','paid_at'):
            o[key]=number_or(row,key)
        links=row['surplus_order_ids']
        if isinstance(links,str):
            links=json.loads(links,object_pairs_hook=unique)
        if links is None:
            links=[]
        if type(links) is not list or not all(type(n) is int and 0<n<2**63 for n in links):
            raise Invalid('invalid credit sources')
        o.update(period=row['period'],trade_no=row['trade_no'],callback_no=row['callback_no'] or '',
                 surplus_order_ids=sorted(links))
        orders.append(o)
    wallets=[]
    openings={integer(r,'user_id'):r for r in raw['opening_balances']}
    if len(openings)!=len(raw['opening_balances']) or set(openings)!={u['id'] for u in raw['v2_user']}:
        raise Invalid('wallet opening scope mismatch')
    for u in raw['v2_user']:
        start=openings[u['id']]
        wallets.append({'user_id':u['id'],'balance':integer(u,'balance'),
              'commission':integer(u,'commission_balance'),'initial_balance':integer(start,'balance'),
              'initial_commission':integer(start,'commission')})
    entries=[]
    for pocket in ('balance','commission'):
        for row in raw['v2_'+pocket+'_ledger']:
            if type(row['amount']) is not int or abs(row['amount'])>=2**63:
                raise Invalid('invalid ledger amount')
            e={field:row[field] for field in ('type','source_key','status','amount')}
            e.update(id=integer(row,'id'),user_id=integer(row,'user_id'),pocket=pocket,
                trade_no=row['trade_no'] or '',order_id=number_or(row,'order_id'),
                balance_before=number_or(row,'balance_before',None),
                balance_after=number_or(row,'balance_after',None),created_at=integer(row,'created_at'))
            entries.append(e)
    return {'currency':raw['policy']['currency'],'wallets':sorted(wallets,key=lambda w:w['user_id']),
          'orders':sorted(orders,key=lambda o:o['id']),'entries':sorted(entries,key=lambda e:(e['pocket'],e['id']))}

FINANCIAL={'v2_order','v2_balance_ledger','v2_commission_ledger','opening_balances'}

NETWORK={'v2_server_v2node','v2_node_entry_setting','v2_node_entry_pool','v2_node_entry_client_policy'}

def decimal_int(v):
    if type(v) is int and 0<=v<2**63:
        return v
    if isinstance(v,str) and re.fullmatch('[0-9]{1,18}',v):
        return int(v)
    raise Invalid('unsupported numeric value')

def rate_bp(value):
    rate=str(value)
    if not re.fullmatch(r'[0-9]{1,3}(?:\.[0-9]{1,4})?',rate):
        raise Invalid('unsupported rate precision')
    whole,_,fraction=rate.partition('.')
    return int(whole)*10000+int(fraction.ljust(4,'0'))

def nodes(raw):
    # Entry hosts must be resolved by a trusted source exporter. Never read
    # source encryption secrets or silently fall back to the wrong address.
    servers={integer(row,'id'):row for row in raw['v2_server_v2node']}
    if len(servers)!=len(raw['v2_server_v2node']):
        raise Invalid('duplicate node')
    index={}
    for field in sorted(NETWORK-{'v2_server_v2node'}):
        for item in raw[field]:
            n=integer(item,'server_id')
            if item['server_type']!='v2node' or n not in servers:
                raise Invalid('unmapped server type or id')
            if field!='v2_node_entry_setting' and not flag(item,'enabled'):
                continue
            index.setdefault((field,n),[]).append(item)
    out=[]
    for n,row in servers.items():
        settings=index.get(('v2_node_entry_setting',n),[])
        pool=index.get(('v2_node_entry_pool',n),[])
        policies=index.get(('v2_node_entry_client_policy',n),[])
        if len(settings)>1 or (pool and not settings) or (policies and not pool):
            raise Invalid('incomplete node policy')
        setting=settings[0] if settings and pool else None
        entries=[]
        for item in sorted(pool,key=lambda x:(integer(x,'priority'),integer(x,'id'))):
            if not item.get('host'):
                raise Invalid('verified entry host required')
            entries.append(dict(host=item['host'],port=decimal_int(item['port']),
                name=item['name'],primary=flag(item,'is_primary')))
        if not entries:
            entries.append(dict(host=row['host'],port=decimal_int(row['port']),name=row['name'],primary=True))
        tls=row['tls_settings'] or {}
        if isinstance(tls,str):
            tls=json.loads(tls,object_pairs_hook=unique)
        trust=tls.get('fcn_trust_mode','ca')
        if trust not in ('ca','spki') or (trust=='spki' and not tls.get('fcn_spki_sha256')):
            raise Invalid('unverified node identity')
        groups=row['group_id']
        if isinstance(groups,str):
            groups=json.loads(groups)
        if type(groups) is not list:
            raise Invalid('expected group list')
        rate=rate_bp(row['rate'])
        mapped=[]
        for policy in sorted(policies,key=lambda x:(integer(x,'priority'),integer(x,'id'))):
            mapped.append({k:policy[k] or '' for k in ('client_family','client_platform','user_agent',
                'min_version','max_version','visibility','delivery_mode','check_url')})
            mapped[-1]['check_interval']=integer(policy,'check_interval')
        out.append(dict(id=n,parent=number_or(row,'parent_id'),rank=number_or(row,'sort'),
            name=row['name'],groups=sorted(decimal_int(g) for g in groups),protocol=row['protocol'],
            rate_bp=rate,enabled=flag(row,'show'),
            sni=tls.get('server_name') or '',pin=tls['fcn_spki_sha256'] if trust=='spki' else '',
            visibility=setting['client_visibility_mode'] if setting else 'all',
            mode=setting['delivery_mode'] if setting else 'primary_only',
            check_url=setting['check_url'] if setting else '',
            check_interval=integer(setting,'check_interval') if setting else 0,
            entries=entries,policies=mapped))
    if not out:
        raise Invalid('no migrated nodes')
    return sorted(out,key=lambda n:n['id'])

TRAFFIC={'v2_stat_user','traffic_barriers'}

def receipt(old):
    rows=old['rows']
    if type(rows) is not dict or not 0<len(rows)<=50000:
        raise Invalid('invalid traffic payload')
    for user,pair in rows.items():
        if not re.fullmatch('[1-9][0-9]{0,18}',user) or int(user)>=2**63 or type(pair) is not list or len(pair)!=2 or any(type(n) is not int or not 0<=n<2**63 for n in pair):
            raise Invalid('invalid traffic pair')
    canonical=json.dumps(rows,sort_keys=True,separators=(',',':')).encode('ascii')
    return dict(batch=old['batch'],fingerprint=hashlib.sha256(canonical).hexdigest())

def traffic(raw):
    history=[]
    barriers=[]
    for row in raw['v2_stat_user']:
        if row['record_type']!='d':
            raise Invalid('non-daily record requires review')
        history.append(dict(user_id=integer(row,'user_id'),record_at=integer(row,'record_at'),
            rate_bp=rate_bp(row['server_rate']),u=integer(row,'u'),d=integer(row,'d')))
    for b in raw['traffic_barriers']:
        barriers.append(dict(node=integer(b,'node'),cut=integer(b,'cut'),pending=integer(b,'pending'),
            queues_empty=flag(b,'queues_empty'),unconfirmed=integer(b,'unconfirmed'),
            applied=sorted((receipt(x) for x in b['applied']),key=lambda x:x['batch'])))
    return dict(history=sorted(history,key=lambda r:(r['user_id'],r['record_at'],r['rate_bp'])),
                barriers=sorted(barriers,key=lambda b:b['node']))

GATEWAY={'dg_users','dg_devices','dg_sessions'}

def gateway(raw):
    users={}; accounts={}; people=[]; devices=[]; sessions=[]
    for row in raw['v2_user']:
        if not row['deleted_at']:
            key=row['uuid'].lower()
            if key in accounts:
                raise Invalid('duplicate uuid')
            accounts[key]=row
    for row in raw['dg_users']:
        uid=row['id']
        uuid=row['business_user_id'].lower()
        owner=accounts.get(uuid)
        if not owner or owner['email'].strip().lower()!=row['email'].strip().lower() or not uid or uid in users:
            raise Invalid('gateway identity requires review')
        n=integer(owner,'id')
        users[uid]=n
        people.append(dict(user_id=n,uuid=uuid,device_limit=number_or(row,'device_limit'),
          device_limit_override=None if row['device_limit_override'] is None else integer(row,'device_limit_override')))
    for row in raw['dg_devices']:
        data={k:row[k] or '' for k in ('id','device_id_hash','device_name','platform','app_version','os_version','status')}
        devices.append(dict(data,user_id=users[row['user_id']],created_at=integer(row,'created_at'),
            last_seen_at=max(integer(row,'last_seen_at'),integer(row,'last_login_at')),
            revoked_at=number_or(row,'revoked_at')))
    for row in raw['dg_sessions']:
        sessions.append(dict(user_id=users[row['user_id']],device_id=row['device_id'],token_hash=row['token_hash'],
            subscribe_token_hash=row['subscribe_token_hash'],status=row['status'],expires_at=integer(row,'expires_at')))
    return dict(users=sorted(people,key=lambda x:x['user_id']),devices=sorted(devices,key=lambda x:x['id']),
                sessions=sorted(sessions,key=lambda x:x['token_hash']))

def normalize(raw):
    if set(raw)-NETWORK-FINANCIAL-TRAFFIC-GATEWAY-COMMUNITY-{'handoff','source','captured','v2_user','verified_sessions','v2_plan','v2_server_group','policy'}:
        raise Invalid('unmapped top-level data')
    snapshot={'source': raw['source'],'captured':integer(raw,'captured'),
              'version':1,'users':[],'sessions':[]}
    for row in raw['v2_user']:
        deleted=row['deleted_at']
        u={'email':'','uuid':'','password':'','password_algo':'','password_salt':'','subscription_sha256':'',
           'id':integer(row,'id'),'created_at':integer(row,'created_at'),
           'deleted_at':0 if deleted is None else integer(row,'deleted_at'),
           'banned':flag(row,'banned'),'is_admin':flag(row,'is_admin'),'is_staff':flag(row,'is_staff')}
        if not u['deleted_at']:
            u.update(email=row['email'],uuid=row['uuid'].lower(),password=row['password'],
                     password_algo=row['password_algo'] or '',password_salt=row['password_salt'] or '')
            if row['token']:
                u['subscription_sha256']=hashlib.sha256(row['token'].encode()).hexdigest()
        snapshot['users'].append(u)
    for row in raw['verified_sessions']:
        # Only digests from an independently validated legacy session list.
        # Gateway HMAC identifiers are a separate namespace.
        if not flag(row,'verified') or not re.fullmatch('[0-9a-f]{64}',row['auth_sha256']):
            raise Invalid('unverified session')
        snapshot['sessions'].append({'user_id':integer(row,'user_id'),
            'auth_sha256':row['auth_sha256'],'expires':integer(row,'expires'),
            'revoked':flag(row,'revoked')})
    snapshot['users'].sort(key=lambda x:x['id'])
    snapshot['sessions'].sort(key=lambda x:x['auth_sha256'])
    if set(raw)&{'v2_plan','v2_server_group','policy'}:
        snapshot['rights']=rights(raw)
    if set(raw)&FINANCIAL:
        snapshot['finance']=finance(raw)
    if set(raw)&NETWORK:
        snapshot['nodes']=nodes(raw)
    if set(raw)&TRAFFIC:
        snapshot['traffic']=traffic(raw)
    if set(raw)&GATEWAY:
        snapshot['gateway']=gateway(raw)
    if set(raw)&COMMUNITY:
        snapshot['community']=project(raw,integer,number_or,flag,Invalid)
    if 'handoff' in raw:
        if not isinstance(raw['handoff'],dict):
            raise Invalid('missing handoff controls')
        snapshot['handoff']=raw['handoff']
    return snapshot

def main():
    if sys.stdout.isatty():
        sys.exit('Sensitive result requires a private pipe. Do not print it to a terminal.')
    try:
        data=sys.stdin.buffer.read(MAX_BYTES+1)
        if len(data)>MAX_BYTES:
            raise Invalid('snapshot too large')
        doc=normalize(json.loads(data,object_pairs_hook=unique))
        json.dump(doc,sys.stdout,allow_nan=False,separators=(',',':'))
    except Invalid as exc:
        sys.exit(str(exc))
    except (ValueError,TypeError,KeyError,AttributeError,RecursionError):
        sys.exit('invalid input or missing required fields')
if __name__=='__main__':
    main()
