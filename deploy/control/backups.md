# FastCat 数据库备份与系统任务

适用于原生面板。菜单位于「系统设置 → 数据库备份」「系统设置 → 系统任务」，只有管理员能访问。工作概览和任务中心提供入口。安装后默认关闭自动备份，时间为北京时间 03:00，本地 3 份，云端 30 天。每次轮询只补最近一次错过的计划。原有升级脚本仍先执行 fcp-panel backup，升级快照与面板定时备份独立管理。

在「备份设置」选择每小时、每 3、6、12 小时、每天或每周一。旧设置默认每天执行。北京时间为基准，选择每 6 小时并设置为 03:00 时，每日 03:00、09:00、15:00、21:00 执行。修改频率后从下一个时间点开始。

## 配置本地备份

1. 在离线可信机器使用 age-keygen 生成 X25519 身份，将私钥、面板站点密钥和部署配置分开离线保存。私钥不要放入面板、数据库、备份目录或云存储。签名密钥、支付密钥、云配置等站点密钥不由 pg_dump 导出。
2. API 服务账号需要可执行的 pg_dump，版本与 PostgreSQL 主版本相同或更高，数据库连接使用 FCP_DB。为 API 建立独立持久化私有目录，权限 0700。多副本需共享同一私有目录和密钥。容器需额外提供 pg_dump、rclone 及挂载持久目录。外置 TLS 数据库应显式配置 PGSSLMODE、PGSSLROOTCERT，必要时配置 PGSSLCERT 和 PGSSLKEY。
3. 在 API 服务的受保护环境文件中设置以下变量，重启 API 后确认状态。替换示例中的所有占位值。保留现有 FCP_SEED。

```ini
FCP_BACKUP_DIR=/var/lib/fastcat/backups
FCP_BACKUP_RECIPIENT=age1替换为离线生成的公钥
```

4. 先手动备份并完成一次恢复演练，再开启定时任务。备份在 API 的后台循环执行，pg_dump 使用独立子进程和现有数据库权限。跨进程通过 PostgreSQL 会话锁互斥，需要直连或会话级连接池。单次作业最长 2 小时。大库应在低峰期运行，并预留足够磁盘、网络和数据库连接。仅提供压缩、加密的逻辑备份，未提供时间点恢复。

## 配置异地目标

安装 rclone 并确认 API 服务的 PATH 能找到它。每份文件均先本地加密，再上传和回读比对 SHA-256，回读会产生云端出网流量。每个目标失败后最多再尝试三次。详情可重传失败目标。云端按文件创建日期，在后续成功上传到相同目标时清理，停用或更换目标后需自行管理原存储。不要将一个目标名称重新指向其他存储。Google Drive 删除遵循其回收站策略。

- 阿里云 OSS、腾讯云 COS 在云资源中添加可用云账号，在备份设置选择账号、地域和已存在的私有桶。建议用限定备份前缀的账号，允许列举、上传、读取、删除和分片操作。
- AWS S3、Cloudflare R2 等使用受保护的 rclone 配置文件，将专用桶设为 alias 根目录，例如在 rclone 中建立别名 archive，指向 s3store:private-backups。环境文件设置 FCP_RCLONE_CONFIG=/etc/fastcat/backup.conf 和 FCP_BACKUP_REMOTES=archive。多个别名以英文逗号分隔。账号凭据保存在受限文件中。
- Google Drive 要启用 Drive API，创建 Web 应用 OAuth 客户端。使用面板实际 HTTPS 域名登记以下回调地址，在反代保留原始 Host，允许 GET 回调，避免将授权码记录到访问日志。

```ini
FCP_DRIVE_ID=替换为客户端ID
FCP_DRIVE_SECRET=替换为客户端密钥
FCP_DRIVE_REDIRECT=https://panel.example.org/v1/backup/google/callback
```

默认在「数据库备份」点击「绑定 Google Drive」，在有浏览器的本机运行 `rclone authorize drive eyJzY29wZSI6ImRyaXZlLmZpbGUifQ`，参数指定 drive.file。将终端两条分隔线之间的结果粘贴到面板，验证后在备份设置勾选 Google Drive。无需创建自己的 Google 应用，面板域名变更不影响本地授权。请勿分享授权结果或保存在工单中。服务器使用 rclone 刷新访问令牌，配置文件仅在独立临时目录内短暂存在。

如需自定义应用，进入「高级设置」。首次使用时，如果没有预设环境变量，先在 Google Cloud 登记面板显示的回调地址，导入下载的 Web 应用客户端 JSON，也可展开手动填写。后台配置优先于环境变量，密钥加密存储且不回显。完成 Google 登录后自动回到面板，在「备份设置」勾选 Google Drive 并保存。测试连接通过刷新令牌和读取 Drive 账号验证访问，不上传文件。备份或测试时若 Google 明确返回 invalid_grant，系统任务监控会发送一次失效通知，重新授权后发送恢复通知。若需更换客户端凭据，先取消备份目标并解除绑定，再进入高级设置。只请求 drive.file 权限。刷新令牌使用站点密钥派生的密钥加密存储，回调需要同浏览器的一次性授权状态，10 分钟内有效。中断授权时先取消备份目标再断开，彻底撤销还需要在 Google 账号中移除授权。首次成功上传后检查 FastCat/Backups 目录。

## 恢复演练

在隔离主机下载密文，核对详情中的 SHA-256。使用独立空库，禁止连接生产库。示例假设本地 PostgreSQL 已经启动。

```bash
set -euo pipefail
sha256sum fastcat-example.dump.age
createdb fastcat_restore_lab
age -d -i /offline/backup.key fastcat-example.dump.age | pg_restore --exit-on-error --no-owner --no-acl -d fastcat_restore_lab
psql -X -d fastcat_restore_lab -c 'SELECT count(*) FROM accounts' -c 'SELECT count(*) FROM orders'
```

校验订单、流量、授权与关键数据，在隔离网络禁用对外发送、自动备份与支付回调。恢复到正式环境前另行补齐角色、站点密钥和 worker.sql 权限，核对快照后的数据差异。面板不提供在线覆盖恢复。

## 检查任务

部署时先迁移 API 数据库，再按原流程执行 deploy/control/worker.sql，最后启动 Worker。任务由现有业务循环记录，运行历史保留 14 天，页面展示最近 15 条。高频任务只保存当前状态、异常和恢复。定时任务上次完成距离现在超过两个周期加一分钟时显示停滞。备份失败、普通任务连续失败 3 次或停滞触发通知中心的系统任务异常事件，恢复后发送一次恢复事件。实际送达依赖通知规则、网关和管理员绑定。若 API 或数据库整体停机，需另有站外监控。
