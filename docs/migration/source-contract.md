# 冻结快照与复核清单

## 适用范围

这里定义一次性导入器接受的离线数据。输入是经过检查的 JSON 投影。后台支持[手动上传双库备份](manual-upload.md)，不会直连旧系统。真实库需要先核对字段、枚举、时区、队列和权限，再由有权访问数据的人员准备同一冻结点的投影和独立对账材料。实验阶段只使用程序生成的虚构数据。

## 一次交接包含什么

每个来源只允许一个冻结批次。`source` 在本次交接和重试中保持不变，使用英文字母或数字开头的 1–63 位字母、数字、下划线或短横线。`captured` 是全局冻结点，使用 UTC Unix 秒。旧业务日历按 `Asia/Shanghai` 计算。时间戳统一到秒，金额用人民币分，已计费字节与网络原始字节分开。整数须使用十进制 JSON 整数，标记采用布尔值或 0、1。单份输入与转换结果各自不超过 64 MiB，单份目标线路清单和控制数文件各不超过 1 MiB。超出限制应止步预检，禁止切片覆盖导入。

下表列出完整演练使用的原始投影。字段清单由 `python3 -B tests/migration/test_handoff.py --raw` 生成合成示例，具体转换见 `tools/fcboard/normalize.py` 和 `community.py`。数组为空与表缺失含义不同。没有业务记录的部分保留空数组，必须有证据证明源表确实为空。禁止用空数组跳过未导出的在用数据。

| 投影 | 核对重点 | 说明 |
| --- | --- | --- |
| `v2_user`、`verified_sessions` | 旧用户 ID、UUID、邮箱、注销/停用、验证器、设备与套餐字段、会话有效性 | 已验证的业务会话含 `user_id`、`auth_sha256`、`verified`、`revoked`、`expires`。上游负责核实签发、缓存、所属用户和撤销。无法核实的会话应失效，用户重新登录。旧员工和管理员只生成会员身份 |
| `policy`、`v2_server_group`、`v2_plan` | 时区、币种、流量重置、价格、套餐组和用户个人差异 | 套餐 `transfer_enable` 单位为 GiB。用户额度、`u`、`d` 均为字节。空值或 0 台只兼容旧用户。新套餐限 1–200 台。套餐初始关闭销售、续费和提前开启周期 |
| `opening_balances`、`v2_order`、`v2_balance_ledger`、`v2_commission_ledger` | 每个用户一份独立期初余额和佣金，历史订单及增减明细 | 钱包明细的 `amount` 有正负号。佣金流水与余额流水采用同样的主键和金额字段。保留退款、折抵、手续费、交易号。历史订单不能重复发放或计佣 |
| `v2_server_v2node`、`v2_node_entry_setting`、`v2_node_entry_pool`、`v2_node_entry_client_policy` | V2node 节点、父子关系、协议、入口与实际版本策略 | 旧地址由可信源在离线导出侧核准，禁止填入证书私钥。倍率保留最多四位小数。手动指定 FCP 线路时用整数基点 |
| 选填的 `v2_server_shadowsocks`、`v2_server_vmess`、`v2_server_vless`、`v2_server_trojan`、`v2_server_tuic`、`v2_server_hysteria`、`v2_server_anytls` | 旧独立协议表 | 编号与父节点引用按来源、原表类型区分。保留服务器原编号。加密入口另传冻结资料的 `entry_hosts`，详见[旧版节点](legacy-nodes.md) |
| `v2_stat_user`、`traffic_barriers` | 每日历史、冻结点、节点待发/未知批次、队列、已计费批次 | 每个提供服务的独立节点或父节点按 `node_type` 和 `node` 提供交接记录，缺少类型时默认为 v2node。每个已计批次含 `batch` 与 `rows`，后者按旧用户 ID 字符串记录一对上传、下载字节。规范化输出只保留批次号和内容摘要。日报不能再加到期初已用量 |
| `dg_users`、`dg_devices`、`dg_sessions` | 设备网关业务 UUID 与邮箱双重核对，设备身份、限额覆盖、最近活动、会话和订阅摘要 | 不带 IP、明文登录令牌、业务令牌密文或二维码。停用、撤销、过期与不可归属的设备不得直接放行。网关和业务登录各自核验 |
| `referral_terms`、`v2_invite_code`、`v2_commission_log`、`v2_referral_reward` | 邀请边、实际会员折扣与返佣率、多级收款人与入账方式 | `referral_terms` 按旧服务实际生效结果导出。多级返佣需逐笔保留收款人、订单、金额及时间。未结清的旧返佣阻止切换 |
| `v2_coupon_template`、`v2_user_coupon`、`v2_giftcard`、`v2_giftcard_redemption` | 适用周期、套餐、锁定状态、有效期、兑换人、已入账权益 | 兼容项按约定承接，其余保留历史。未解决的有效或待生效权益必须先处理。普通报告不展示完整卡码 |
| `v2_ticket`、`v2_ticket_message`、`v2_notice`、`v2_knowledge` | 工单和消息归属、回复顺序、公告与文档、双语正文 | 旧历史不能触发新工单通知或重复推送。工单附件、外部图片与链接需要另验 |

业务侧投影 **不含** `handoff`。管理员按旧权限组复核独立的目标线路清单，再由 `line_review.py assemble` 把映射和独立控制数绑定到该冻结点。对每组同时核准成员范围、倍率和线路可用性。工具不会按名称、地址或相同倍率自动挑选目标。目标清单目前只接受 `synthetic-loopback`。带有 `handoff` 的测试样本不能重新作为未复核草稿使用。

## 复现一个合成映射

在独立副本的 FastCat-Platform 目录执行。每次重新生成样本都可能产生不同时间，必须在同一份样本上完成全部步骤。

```sh
set -eu
umask 077
sample=$(mktemp -d)
python3 -B tests/migration/test_handoff.py --raw > "$sample/source.json"
python3 -B tools/fcboard/line_review.py draft < "$sample/source.json" > "$sample/map.json"
python3 -B tools/fcboard/totals.py < "$sample/source.json" > "$sample/controls.json"

# 只给合成样本内的组 2 分配已建的 1.25 倍模拟线路
python3 -B - "$sample/map.json" <<'PY'
import json, sys
from pathlib import Path
path = Path(sys.argv[1])
doc = json.loads(path.read_text())
if [g['group_id'] for g in doc['groups']] != [2]:
    raise SystemExit('unexpected demo group')
doc['groups'][0]['lines'] = [{'line_id':'fcp-basic', 'rate_bp':12500}]
path.write_text(json.dumps(doc))
PY

python3 -B tools/fcboard/line_review.py review --map "$sample/map.json" \
  --lines tests/migration/testdata/lines.json < "$sample/source.json"
python3 -B tools/fcboard/line_review.py assemble --map "$sample/map.json" \
  --lines tests/migration/testdata/lines.json --controls "$sample/controls.json" \
  < "$sample/source.json" > "$sample/frozen.json"
python3 -B tools/fcboard/preflight.py --template < "$sample/frozen.json" > "$sample/checks.json"
```

运行 `bash tests/migration/lab.sh 10` 会在一次性隔离库中使用自带的合成样本，从预演到恢复完整复验。上面的命令只用于了解字段、手动选线和核对范围。不要把真实用户数据放入示例目录或自动测试。

## 独立控制数与保密

- 合成数据用 `tools/fcboard/totals.py` 从原始行计算控制数。这个工具只能证明转换前后自洽。正式检查必须在同一冻结点，从独立源查询、账单和审计记录取得控制数，不能从待导入的文件反推。用户数、期初余额、佣金、订单、已用量、日流量和回执等分别核对。总额相同也要核对每个收款人、每条授权和每个设备归属。
- 禁止输出密码验证器、订阅凭据、登录会话、网关密钥、卡码、服务令牌及任何用户原始内容到控制台、版本库、普通报告或聊天。即使完成规范化，文件仍含敏感数据。正式处理必须使用受限的本地通道、加密存储和独立的密钥保管。
- 真实差异、缺失证据和回退能力由[正式交接检查](cutover-boundary.md)逐项复核。任何演练输出都不会授权写入生产。
