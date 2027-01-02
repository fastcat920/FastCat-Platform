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

# Keep in sync with fcNodeID. V2node retains its original numeric ID.
NODE_KINDS=('v2node','shadowsocks','vmess','vless','trojan','tuic','hysteria','anytls')
OPTIONAL_NETWORK={'v2_server_'+kind for kind in NODE_KINDS[1:]}

def wire_id(kind,value):
    if kind=='v2ray': kind='vmess'
    if kind=='hysteria2': kind='hysteria'
    if kind not in NODE_KINDS or not 0<value<2**32:
        raise Invalid('invalid node namespace or id')
    return NODE_KINDS.index(kind)*2**32+value

def legacy_obj(v):
    if not v: return {}
    if isinstance(v,str): v=json.loads(v,object_pairs_hook=unique)
    if v in (None,[]): return {}
    if type(v) is not dict: raise Invalid('expected protocol object')
    return v

def legacy_list(v):
    if not v: return []
    if isinstance(v,str): v=json.loads(v,object_pairs_hook=unique)
    if v is None: return []
    if type(v) is not list: raise Invalid('expected array')
    return v

def endpoint(host,port,name,primary,disabled=False):
    ports=str(port)
    first=re.split('[,-]',ports)[0]
    item=dict(host=host,port=decimal_int(first),name=name,primary=primary and not disabled)
    if ports!=first: item['ports']=ports
    if disabled: item['disabled']=True
    return item

def transport(row,tls,protocol):
    # Whitelist public fields. Raw server settings, passwords, API keys and
    # private certificates must never enter the upload preview or node list.
    net=legacy_obj(row.get('network_settings') or row.get('networkSettings'))
    header=legacy_obj(net.get('headers'))
    obfs=legacy_obj(row.get('obfs_settings'))
    options={}
    for k in ('server_port','tls','up_mbps','down_mbps','created_at'):
        if row.get(k): options[k]=decimal_int(row[k])
    for k in ('listen_ip','network','cipher','flow','obfs','congestion_control','udp_relay_mode'):
        if row.get(k): options[k]=row[k]
    for k in ('public_key','short_id','cert_mode','fingerprint','ech','ech_config'):
        if tls.get(k): options[k]=tls[k]
    for k in ('disable_sni','zero_rtt_handshake'):
        if row.get(k) in (1,True,'1'): options[k]=True
    if any(v in (1,True,'1') for v in (row.get('insecure'),row.get('allow_insecure'),
            tls.get('allow_insecure'),tls.get('allowInsecure'))):
        options['allow_insecure']=True
    if row.get('padding_scheme'):
        padding=row['padding_scheme']
        if isinstance(padding,str) and not padding.lstrip().startswith('['):
            padding=padding.splitlines()
        options['padding_scheme']=legacy_list(padding)
    options.update(path=net.get('path') or obfs.get('path'),service_name=net.get('serviceName'),
        http_mode=net.get('mode'),host=header.get('Host') or net.get('host') or net.get('Host') or obfs.get('host'))
    if row.get('encryption') not in (None,'','none'):
        options['encryption']=row['encryption']
    if protocol=='shadowsocks' and not str(options.get('cipher','')).startswith('2022-'):
        options.pop('created_at',None)
    return {k:v for k,v in options.items() if v}

def nodes(raw):
    servers={}
    for kind in NODE_KINDS:
        for row in raw.get('v2_server_'+kind,[]):
            key=wire_id(kind,integer(row,'id'))
            if key in servers: raise Invalid('duplicate node')
            servers[key]=(kind,row)
    index={}
    for field in sorted(NETWORK-{'v2_server_v2node'}):
        for item in raw[field]:
            n=wire_id(item['server_type'],integer(item,'server_id'))
            if n not in servers: raise Invalid('unmapped server type or id')
            index.setdefault((field,n),[]).append(item)
    out=[]
    # A live child can depend on a parent hidden from the subscriber list.
    active_parents={wire_id(kind,decimal_int(r['parent_id'])) for kind,r in servers.values()
                    if r.get('parent_id') and flag(r,'show')}
    hosts=raw.get('entry_hosts',{})
    if type(hosts) is not dict: raise Invalid('expected entry host map')
    used=set()
    for n,(kind,row) in servers.items():
        parent=wire_id(kind,decimal_int(row['parent_id'])) if row.get('parent_id') else 0
        if parent and parent not in servers: raise Invalid('missing parent')
        if kind=='v2node': protocol=row['protocol']
        elif kind=='hysteria':
            version=decimal_int(row.get('version') or 1)
            if version not in (1,2): raise Invalid('unknown hysteria version')
            protocol='hysteria2' if version==2 else 'hysteria'
        else: protocol=kind
        settings=index.get(('v2_node_entry_setting',n),[])
        pool=index.get(('v2_node_entry_pool',n),[])
        policies=index.get(('v2_node_entry_client_policy',n),[])
        if len(settings)>1 or (pool and not settings) or (policies and not settings):
            raise Invalid('incomplete node policy')
        setting=settings[0] if settings else {}
        entries=[]
        for item in sorted(pool,key=lambda x:(integer(x,'priority'),integer(x,'id'))):
            key=str(item['id'])
            if key in used: raise Invalid('duplicate entry id')
            used.add(key)
            host=hosts.get(key) or item.get('host')
            if not host or (item.get('host') and item['host']!=host):
                raise Invalid('verified entry host required')
            entries.append(endpoint(host,item['port'],item['name'],flag(item,'is_primary'),not flag(item,'enabled')))
        if not any(not e.get('disabled') for e in entries):
            entries.insert(0,endpoint(row['host'],row['port'],row['name'],True))
        tls=legacy_obj(row.get('tls_settings') or row.get('tlsSettings'))
        trust=tls.get('fcn_trust_mode','ca')
        if trust not in ('ca','spki') or (trust=='spki' and not tls.get('fcn_spki_sha256')):
            raise Invalid('unverified node identity')
        groups=legacy_list(row.get('group_id'))
        mapped=[]
        for policy in sorted(policies,key=lambda x:(integer(x,'priority'),integer(x,'id'))):
            mapped.append({k:policy.get(k) or '' for k in ('client_family','client_platform','user_agent',
                'min_version','max_version','visibility','delivery_mode','check_url')})
            mapped[-1]['check_interval']=decimal_int(policy.get('check_interval') or 0)
            if not flag(policy,'enabled'): mapped[-1]['disabled']=True
        active=flag(row,'show')
        node=dict(id=n,parent=parent,rank=decimal_int(row.get('sort') or 0),
            name=row['name'],groups=sorted(decimal_int(g) for g in groups),protocol=protocol,
            rate_bp=rate_bp(row['rate']),enabled=active or n in active_parents,
            sni=tls.get('server_name') or tls.get('serverName') or row.get('server_name') or (row['host'] if protocol.startswith('fcn-') else ''),
            pin=tls['fcn_spki_sha256'] if trust=='spki' else '',
            visibility=setting.get('client_visibility_mode') or 'all',
            mode=setting.get('delivery_mode') or 'primary_only',
            check_url=setting.get('check_url') or '',
            check_interval=decimal_int(setting.get('check_interval') or 0),
            entries=entries,policies=mapped)
        if not active: node['hidden']=True
        if kind!='v2node': node['kind']=kind
        tags=legacy_list(row.get('tags'))
        if tags: node['tags']=tags
        if not parent:
            opts=transport(row,tls,protocol)
            if opts or not protocol.startswith('fcn-'): node['options']=opts
        out.append(node)
    if set(hosts)-used: raise Invalid('entry host not in frozen database')
    if not out: raise Invalid('no migrated nodes')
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
        barriers.append(dict(node=wire_id(b.get('node_type','v2node'),integer(b,'node')),cut=integer(b,'cut'),pending=integer(b,'pending'),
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
    if set(raw)-NETWORK-OPTIONAL_NETWORK-{'entry_hosts'}-FINANCIAL-TRAFFIC-GATEWAY-COMMUNITY-{'handoff','source','captured','v2_user','verified_sessions','v2_plan','v2_server_group','policy'}:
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
            if row.get('avatar_path'):
                if not re.fullmatch(r'[a-f0-9]{32}\.webp', row['avatar_path']):
                    raise Invalid('invalid avatar filename')
                u['avatar_path']=row['avatar_path']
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
    if set(raw)&(NETWORK|OPTIONAL_NETWORK):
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
