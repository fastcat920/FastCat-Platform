"""Offline projection of FCBoard referral, benefit and support data."""
import hashlib
import json
import re

COMMUNITY={'referral_terms','v2_invite_code','v2_referral_reward','v2_commission_log',
           'v2_coupon_template','v2_user_coupon','v2_giftcard','v2_giftcard_redemption',
           'v2_ticket','v2_ticket_message','v2_notice','v2_knowledge'}

def project(raw,integer,number_or,flag,Invalid):
    def index(rows,key):
        result={}
        for r in rows:
            idx=integer(r,key)
            if idx in result:
                raise Invalid('duplicate community row')
            result[idx]=r
        return result
    def values(row,*keys):
        return {key:integer(row,key) for key in keys}
    def nums(row,*keys):
        return {key:number_or(row,key) for key in keys}
    def seq(v):
        if not v and (v is None or v==''):
            return []
        result=json.loads(v) if type(v) is str else v
        if type(result) is not list:
            raise Invalid('expected a list')
        return result
    def ids(v):
        rows=[]
        for x in seq(v):
            if type(x) not in (int,str) or not re.fullmatch(r'[1-9][0-9]{0,18}',str(x)) or int(x)>=2**63:
                raise Invalid('invalid identifier')
            rows.append(int(x))
        return sorted(rows)
    def digest(code):
        if not code or type(code) is not str:
            raise Invalid('empty gift code')
        return hashlib.sha256(('fcboard/gift/v1\x00'+code.lower()).encode()).hexdigest()
    def byid(rows):
        return sorted(rows,key=lambda r:r['id'])
    people=index(raw['v2_user'],'id')
    effective=index(raw['referral_terms'],'user_id')
    if set(people)!=set(effective):
        raise Invalid('missing effective referral terms')
    terms=[]
    for n in sorted(people):
        row=effective[n]
        # Rates must come from the effective service results, including levels.
        terms.append(dict(user_id=n,invite_user_id=number_or(people[n],'invite_user_id'),
            **values(row,'member_bp','referral_bp'),all_orders=flag(row,'all_orders')))
    codes=[dict(**values(r,'id','user_id','status','created_at'),pv=number_or(r,'pv'),code=r['code'])
           for r in raw['v2_invite_code']]
    shares=[dict(**values(r,'id','invite_user_id','user_id','order_amount','get_amount','created_at'),trade_no=r['trade_no'])
           for r in raw['v2_commission_log']]
    rewards=[dict(**values(r,'id','user_id','reward_value','created_at'),
            **nums(r,'invited_user_id','order_id','granted_at'),event_key=r['event_key'],
            reward_type=r['reward_type'],status=r['status']) for r in raw['v2_referral_reward']]
    coupons=[]
    templates=index(raw['v2_coupon_template'],'id')
    for r in raw['v2_user_coupon']:
        t=templates[integer(r,'template_id')]
        coupons.append(dict(**values(r,'id','user_id','template_id','starts_at','expires_at','created_at'),
            order_id=number_or(r,'order_id'),status=r['status'],name=t['name'],discount_type=t['discount_type'],
            discount_value=integer(t,'discount_value'),first_order_only=flag(t,'first_order_only'),
            stackable=flag(t,'stackable'),enabled=flag(t,'enabled'),plan_ids=ids(t['plan_ids']),periods=sorted(seq(t['periods']))))
    def gift_users(value):
        # Old controller encoded the array before the model's JSON cast.
        if isinstance(value,str) and value.lstrip().startswith('"'):
            return json.loads(value)
        return value
    cards=[]
    for r in raw['v2_giftcard']:
        code=r['code']
        cards.append(dict(**values(r,'id','type','created_at'),**nums(r,'value','plan_id','started_at','ended_at'),
            digest=digest(code),supported=bool(re.fullmatch('[a-zA-Z0-9]{16}',code)),suffix=code[-4:] if len(code)>8 else '',
            name=r['name'] or '',limit_use=number_or(r,'limit_use',None),used_user_ids=ids(gift_users(r['used_user_ids']))))
    uses=[dict(**values(r,'id','giftcard_id','user_id','type','redeemed_at'),**nums(r,'value','plan_id'),
            digest=digest(r['code_snapshot']),name_snapshot=r['name_snapshot'] or '') for r in raw['v2_giftcard_redemption']]
    articles=[]
    for table,kind,field in [('v2_knowledge','guide','body'),('v2_notice','notice','content')]:
        for r in raw[table]:
            guide=kind=='guide'
            articles.append(dict(**values(r,'id','created_at','updated_at'),kind=kind,title=r['title'],title_en=r['title_en'] or '',
                body=r[field],body_en=r[field+'_en'] or '',show=flag(r,'show'),sort=number_or(r,'sort') if guide else 0,
                language=r['language'] if guide else '',category=r['category'] or '' if guide else '',
                category_en=r['category_en'] or '' if guide else '',img_url='' if guide else (r['img_url'] or ''),
                tags='' if guide else (r['tags'] or '')))
    tickets=index(raw['v2_ticket'],'id')
    messages={n:[] for n in tickets}
    for r in raw['v2_ticket_message']:
        messages[integer(r,'ticket_id')].append(dict(**values(r,'id','user_id','created_at','updated_at'),message=r['message']))
    cases=[dict(**values(r,'id','user_id','level','status','reply_status','created_at','updated_at'),
          subject=r['subject'],message=byid(messages[r['id']])) for r in tickets.values()]
    return dict(terms=terms,codes=byid(codes),shares=byid(shares),rewards=byid(rewards),coupons=byid(coupons),
        cards=byid(cards),redemptions=byid(uses),articles=sorted(articles,key=lambda r:(r['kind'],r['id'])),tickets=byid(cases))
