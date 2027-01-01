"""Control totals taken from raw, reviewed rows before normalization.

Only the offline synthetic pipeline may derive its own controls. A live
reconciliation needs independent source queries at the frozen snapshot.
"""
import json
import sys

ROWS = {
    'users':'v2_user','sessions':'verified_sessions','plans':'v2_plan','groups':'v2_server_group',
    'orders':'v2_order','balance_entries':'v2_balance_ledger','commission_entries':'v2_commission_ledger',
    'nodes':'v2_server_v2node','days':'v2_stat_user','barriers':'traffic_barriers',
    'gateway_users':'dg_users','devices':'dg_devices','device_sessions':'dg_sessions',
    'terms':'referral_terms','codes':'v2_invite_code','shares':'v2_commission_log','rewards':'v2_referral_reward',
    'coupons':'v2_user_coupon','cards':'v2_giftcard','redemptions':'v2_giftcard_redemption',
    'tickets':'v2_ticket','messages':'v2_ticket_message',
}
def measure(raw):
    arrays=list(ROWS.values())+['v2_notice','v2_knowledge']
    if any(type(raw[t]) is not list for t in arrays):
        raise ValueError('table not an array')
    counts={field:len(raw[table]) for field,table in ROWS.items()}
    from normalize import OPTIONAL_NETWORK
    nodes=raw['v2_server_v2node']+[n for t in OPTIONAL_NETWORK for n in raw.get(t,[])]
    counts['nodes']=len(nodes)
    people=raw['v2_user']
    orders=raw['v2_order']
    counts.update(
        deleted=sum(bool(u['deleted_at']) for u in people),
        suspended=sum(bool(u['banned'] or u['deleted_at']) for u in people),
        quota_bytes=sum(u['transfer_enable'] for u in people),
        up_bytes=sum(u['u'] for u in people),down_bytes=sum(u['d'] for u in people),
        balance_cents=sum(u['balance'] for u in people),
        commission_cents=sum(u['commission_balance'] for u in people),
        paid_orders=sum(o['status']==3 for o in orders),credited_orders=sum(o['status']==4 for o in orders),
        cancelled_orders=sum(o['status']==2 for o in orders),
        channel_cents=sum(o['total_amount']+(o['handling_amount'] or 0) for o in orders
                          if o['status'] in (3,4) and o['payment_id']),
        enabled_nodes=sum(n['show'] for n in nodes),
        daily_up=sum(d['u'] for d in raw['v2_stat_user']),daily_down=sum(d['d'] for d in raw['v2_stat_user']),
        receipts=sum(len(n['applied']) for n in raw['traffic_barriers']),
        settled_cents=sum(s['get_amount'] for s in raw['v2_commission_log']),
        articles=len(raw['v2_notice'])+len(raw['v2_knowledge']))
    if any(type(t) is not int or not 0<=t<2**63 for t in counts.values()):
        raise ValueError('out of range')
    return counts

if __name__=='__main__':
    from normalize import unique,MAX_BYTES
    try:
        data=sys.stdin.buffer.read(MAX_BYTES+1)
        if len(data)>MAX_BYTES:
            raise ValueError()
        print(json.dumps(measure(json.loads(data,object_pairs_hook=unique)),sort_keys=True))
    except (ValueError,KeyError,TypeError,RecursionError):
        sys.exit('Invalid or incomplete source inventory')
