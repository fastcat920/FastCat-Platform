# 两库手动上传

入口为管理员「网络管理 → 数据迁移」。操作期间固定一个 API 实例，使用 HTTPS、禁止代理记录请求正文或响应正文。Python 3 负责只读解析，不连接旧库，不运行备份中的 SQL。备份可能包含密码摘要、令牌和个人信息，仅在受控环境操作。

## 备份格式

暂停业务写入、定时清理和计量入账，核实队列与待上报批次，在同一冻结窗口分别导出两库。单文件上传和解压均限制为 64 MiB，合计上传不超过 128 MiB。代理需允许带 multipart 开销的请求并设置足够的超时。请勿直接上传二进制数据库文件。

- 面板库使用 UTF-8 MySQL mysqldump，保留带反引号的表和列定义，每条 INSERT VALUES 占一行。仅支持普通字符串、整数、十进制数和 NULL。不要使用触发器、存储过程、函数值、十六进制二进制或自定义分隔符。
- 设备库使用 UTF-8 PostgreSQL pg_dump 纯文本格式，public 模式、COPY FROM stdin、默认制表符分隔，保留 dg_users、dg_devices、dg_sessions。不要使用自定义归档格式。两份备份都可用 gzip 压缩。
- 也可按[字段约定](source-contract.md)上传两份 JSON 对象，面板包含 v2_ 表，设备包含 dg_ 表。时间为 Unix 秒。
- 初检可只提供两库。正式预览还需上传与两库同一时点的冻结资料 JSON，含 source、captured、controls、policy、verified_sessions、opening_balances、traffic_barriers、referral_terms。controls 由独立对账产生，字段见 tools/fcboard/totals.py。其余字段见[数据合同](source-contract.md)。不允许用猜测值补全。没有事务队列、设备网关和对账材料时禁止切换。

## 服务端

默认允许管理员初检，不允许迁入。部署 API 时在受保护的服务环境配置以下变量。不要写入备份文件或提交到仓库。

- FCP_FCBOARD_KEY_HEX 为独立的 32 字节迁移密钥的十六进制表示，重复导入验证依赖它保持稳定。
- FCP_FCBOARD_GATEWAY_KEY_HEX 为旧网关实际使用的 DG_TOKEN_SECRET 字符串原始字节的十六进制表示，原始长度至少 32 字节。需要独立验证旧令牌样本。不要使用新随机值代替。
- FCP_FCBOARD_UNTIL 为兼容截止时间的 Unix 秒。上述三项配置并重启后初始化兼容表。
- FCP_FCBOARD_SERVE_LEGACY 默认关闭。仅在旧后端写入和定时任务停止、旧域名转发和登录、订阅、扫码、移除设备、设备名额及 FCN 链路通过独立验收后才设为 1。此开关仅注册现有兼容路由，不会自动接入旧节点、支付渠道、订阅渲染器或迁移 DNS。

## 提交边界

初检通过后执行回滚式预览，预览在发起者会话中保留十分钟。确认目标库已备份、源端停写后执行，在事务内核验。两分钟内可以提交或回退，超时、进程中断或核验失败均不会自动提交。请求断开后刷新迁移记录，核实提交状态。已提交的数据只能按照[回退边界](cutover-boundary.md)恢复，禁止已产生新写入后直接覆盖。实际切换仍需独立确认 FCP 授权、倍率和连通性。旧设备网关与新面板不能同时处理同一用户的写入。

## 旧版 FastCatAPP 接入

先在隔离副本演练。旧版保留原 OSS 地址、加密和签名、网关和业务域名及证书。新版继续读取独立的发现配置并使用 /v1。不要将旧版 OSS 文件替换成新版配置。

1. 按上文提供迁移密钥、原网关密钥和截止时间。为专用 API 容器只读挂载受管理员控制的目录，例如在 api 服务的 volumes 追加 `/srv/fastcat-legacy:/run/fcboard:ro`，确保容器 UID 65532 可读且普通用户不可读。通过 api.env 设置 `FCP_FCBOARD_RUNTIME=/run/fcboard` 和 `FCP_FCBOARD_SERVE_LEGACY=1`，重建 API 容器。所有副本使用一致的密钥和运行目录。只做数据导入可以省略本步骤的运行目录和服务开关。
2. 运行目录放置本仓库 tools/fcboard/render.php、runtime.json，以及审核过的 FC-Board 子目录。后者按原相对路径保留 app/Protocols/FastCatV1.php、app/Services 下的 FastCatSubscriptionCipher.php、NodeEntryPoolService.php、NodeSecurity/UaClassifierService.php 和 vendor/symfony 下的 yaml、deprecation-contracts 依赖。无需启动 Laravel。禁止从上传的数据库包加载 PHP 或将运行目录放在公开站点中。
3. runtime.json 严格要求下列字段。用旧客户端认可的订阅密钥 ID 和 32 字节密钥的 Base64 表示替换占位符。nodes 按旧节点 ID 索引，source 与迁移源一致，token_hash 是原节点 API token 的 SHA-256 小写十六进制。config 整体替换为该节点经核准的原配置响应，含 protocol、base_config、server_port 和 tls_settings。示例不可直接部署。accept_old_links 默认建议填 false，只有核验过历史订阅令牌摘要及权限后才考虑开启。密钥和节点配置不得提交 Git 或写入 OSS。

```json
{
  "key_id": "replace",
  "key": "<base64>",
  "accept_old_links": false,
  "nodes": {
    "71": {"source": "old", "token_hash": "<sha256>", "config": {}}
  }
}
```

4. 管理员进入「内容与发布 → 客户端配置 → 旧版客户端兼容」。网关与业务 API 分别按优先级填写 HTTPS 根地址，首个网关用于生成订阅链接。业务域名仅供原 OSS 配置使用，新面板直接查询迁入的数据。填写会员中心和不晚于服务端截止时间的兼容截止时间。先保存未启用配置。确认依赖加载后在隔离环境开启客户端接口。该开关只控制旧版客户端请求，节点计量、支付回调及会话交换仍有独立控制，关闭全部旧路由需要关闭服务端开关并重启。
5. 为所有旧地址（含历史缓存地址）保留 /api/v1/ 原路径、查询参数、请求头及方法，代理到新面板。旧节点另需 /api/v2/server/config 和 /api/v1/server/UniProxy/，按节点来源限制访问。避免记录含 token 的 URL。保留原域名时通常无需重发 OSS。若地址变更，在「云资源 → 自定义文件分发」打开含 gateway_urls 和 domains 数组的原修订，在表单模式点击「填入旧版兼容地址」。核对三个字段及其余内容、加密签名与发布目标后手动发布。该操作不会设置代理或自动切换域名。
6. 映射条数仅说明文件已加载。逐台核对迁入节点、协议、计量切点和实际可用性。测试所有网关的 /api/v1/guest/comm/config、首个网关故障时的备用网关、原会话心跳、密码和扫码登录、订阅解码、连接和计量。首个网关用于订阅，需独立保证其高可用。正式切换前按切换边界冻结旧写入，禁止新旧后台同时写入。完成真机和历史缓存验证前保留旧服务以便回退。
