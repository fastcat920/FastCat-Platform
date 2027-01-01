"""Check evidence completeness offline. No live execution or authorization path.

Evidence references are pointers to signed reports reviewed outside this tool.
The checker enforces scope and snapshot binding, not authenticity of a report.
"""
import argparse
import hashlib
import json
import sys

from line_review import Invalid, name, number, parse, read_file, require


REQUIRED = {
    "mysql_and_gateway_schema": "比对实际旧库、设备网关、字段语义和目标库结构",
    "source_completeness": "冻结点独立核对各表行数、余额、佣金、流量和逐用户归属",
    "identities": "处理重复账号、密码恢复、管理员及员工权限",
    "sessions_and_cache": "核实旧业务会话、Redis 撤销记录、网关有效期及独立密钥",
    "subscription_identity": "核对旧订阅域名、协议、签名、模板、版本与平台可见性",
    "plans_and_calendar": "逐套餐核对售卖、续费、旧无限设备、个人覆盖、账期和重置时间",
    "portal_and_recovery": "验证会员中心登录、找回、设备移除和旧端购买引导",
    "orders_and_callbacks": "结清在途订单和提现，核对各实际渠道的签名、退款、折抵和回调重试",
    "commissions_settled": "旧面板结清各级返佣，核对收款人、流水和入账方式",
    "outstanding_benefits": "已处理所有不可承接的有效礼品卡、优惠券和承诺权益",
    "content_and_support": "抽检旧工单、附件、公告、文档和隐私范围",
    "traffic_drain": "核对 Redis 增量、任务队列、计量边界、最后回执和未知批次均已处理",
    "access_readback": "逐用户核对旧权限和实际可领取的新线路，验证拒绝跨组访问",
    "legacy_runtime": "验证独立兼容服务、实际旧版登录和订阅、实际节点拉取与重报",
    "identity_and_bridge_keys": "核对密钥保管、双端签名、兼容截止时间和撤销方式",
    "backup_and_restore": "验证实际源库、目标库、配置、密钥及队列备份可恢复",
    "rollback_deltas": "验证开放新写入后的变更追踪、回灌和停止回退条件",
    "single_writer": "证明旧端已停止写入，新旧之间没有重复扣费或双端结算",
    "side_effects": "确认导入不触发通知、权益重发、外部回调或重复返佣",
    "capacity": "按真实数据量演练导入、查询、订阅、存储和停机窗口",
    "frozen_readback": "独立复核冻结快照、交接清单和目标逐行对账均无差异",
    "release_artifacts": "核对兼容服务、面板、Agent、客户端的实际部署版本和回退包",
}
PLATFORMS = ('android', 'ios', 'tvos', 'macos', 'windows', 'linux')


def digest(doc):
    payload = json.dumps(doc, sort_keys=True, ensure_ascii=False, separators=(',', ':'), allow_nan=False)
    return hashlib.sha256(payload.encode('utf-8')).hexdigest()


def template(doc):
    h = doc['handoff']
    require(doc['version'] == 1 and name(doc['source']) and doc['source'] == h['source']
            and number(doc['captured']) and doc['captured'] == h['captured']
            and doc['users'] and type(h['control']) is dict and h['control']
            and doc['nodes'] and (h['groups'] or h.get('direct_groups') is True) and doc['rights']['groups'], 'incomplete snapshot')
    required = dict(REQUIRED)
    for p in PLATFORMS:
        required['upgrade_'+p] = '真机覆盖安装，验证签名、登录、设备名额和 VPN 连接'
    nodes = set()
    for n in doc['nodes']:
        nid = n['id']
        require(number(nid) and nid not in nodes, 'invalid node identity')
        nodes.add(nid)
        required['node_'+str(nid)] = '核对实际旧节点版本、启停状态、倍率、待发和未确认批次'
    direct = h.get('direct_groups') is True
    if direct:
        require(h['groups'] == [], 'unexpected line map')
    groups = set()
    for g in (doc['rights']['groups'] if direct else h['groups']):
        gid = g['id'] if direct else g['group_id']
        require(number(gid) and gid not in groups, 'invalid group')
        if direct:
            groups.add(gid)
            required['group_'+str(gid)] = '核对迁入组当前 FCP 授权、实际下发、可用性与倍率差异，记录逐线路证据'
            continue
        require(type(g['lines']) is list and g['lines'], 'invalid group map')
        groups.add(gid)
        required['group_'+str(gid)] = '核准该组全部原节点、目标线路、倍率、差异记录和连通性'
        for line in g['lines']:
            require(name(line['line_id']), 'invalid FCP ID')
            required['line_'+line['line_id']] = '核对目标线路实际健康、端口、授权和收发计费'
    require(groups == {g['id'] for g in doc['rights']['groups']}, 'group coverage mismatch')
    return dict(format=1, scope='unverified', snapshot_sha256=digest(doc),
                checks={key: dict(item=title, passed=False, unresolved=None, evidence_ref='')
                        for key, title in required.items()})


def assess(doc, evidence=None):
    expected = template(doc)
    invalid = []
    supplied = {}
    if (type(evidence) is not dict or set(evidence) != set(expected)
            or type(evidence.get('format')) is not int or evidence.get('format') != 1
            or evidence.get('scope') != 'production-readonly'
            or type(evidence.get('checks')) is not dict):
        invalid.append('real_environment_evidence_missing')
    elif evidence.get('snapshot_sha256') != expected['snapshot_sha256']:
        invalid.append('different_snapshot')
    else:
        supplied = evidence['checks']
        if supplied.keys() - expected['checks'].keys():
            invalid.append('unknown_checks')
    for key, spec in expected['checks'].items():
        check = supplied.get(key)
        if (type(check) is not dict or set(check) != set(spec) or check['item'] != spec['item']
                or check['passed'] is not True or type(check['unresolved']) is not int
                or check['unresolved'] != 0 or not name(check['evidence_ref'])):
            invalid.append(key)
    return dict(production_authorized=False, evidence_complete=not invalid,
                status='blocked' if invalid else 'requires_independent_review',
                required_items=len(expected['checks']), blockers=invalid)


def main():
    p = argparse.ArgumentParser(description=__doc__)
    mode = p.add_mutually_exclusive_group()
    mode.add_argument('--template', action='store_true')
    mode.add_argument('--evidence')
    args = p.parse_args()
    try:
        frozen = parse(sys.stdin.buffer)
        if args.template:
            result = template(frozen)
        else:
            result = assess(frozen, read_file(args.evidence) if args.evidence else None)
    except (Invalid, OSError, KeyError, TypeError, ValueError, AttributeError, OverflowError, RecursionError):
        print(json.dumps(dict(production_authorized=False, status='blocked',
                              blockers=['invalid_snapshot_or_evidence'])))
        return 2
    print(json.dumps(result, indent=2, ensure_ascii=False))
    return 3 if result.get('status') == 'blocked' else 0


if __name__ == '__main__':
    sys.exit(main())
