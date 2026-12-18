# 控制台本地部署

用于单机隔离部署。一个环境包含 API、编译后的官网与管理台、后台任务和 PostgreSQL 17。控制台地址默认是 `http://127.0.0.1:18080/#/console`。只在主机回环开放 API 端口。任务进程和数据库均不发布端口。原生应用使用 HTTPS，手机上的回环地址指向手机本身。

## 准备

从仓库根目录运行。需要 Go 1.26、Node.js 与 npm、Python 3、Docker、支持 `up --wait` 的 Compose 和匹配架构的 `postgres:17-alpine` 本地镜像。构建命令不会主动拉取数据库镜像。可将 `FCP_POSTGRES_IMAGE` 指向已验证并下载的 PostgreSQL 17 Alpine 镜像摘要。若 Docker 没有 Compose 插件，脚本也会查找 `build/tools/docker-compose` 和 PATH 中的 `docker-compose`。

先按[原生端配置](../../docs/native.md)生成引导文件。将同一份公开 `bootstrap.json` 交给部署机和所有客户端构建机。离线签名私钥保留在签名机。

```sh
umask 077
export FCP_OSS_BOOTSTRAP="$PWD/.local/oss/bootstrap.json"
export FCP_STACK_PORT=18080
bash tools/stack.sh init local-demo
bash tools/stack.sh build local-demo
bash tools/stack.sh up local-demo
bash tools/stack.sh status local-demo
curl --fail http://127.0.0.1:18080/v1/ready
bash tools/stack.sh manager local-demo
```

1. `init` 校验公开引导文件，然后创建 `.local/stacks/local-demo`。目录权限为 0700，私密文件为 0600。重复初始化会失败，防止意外替换已有凭据。站点名须为 3 至 31 个小写字母、数字或短横线，以字母开头。
2. `build` 检查接口契约、打包网页，针对 Docker 宿主的 x64 或 ARM64 构建服务程序。数据库初始化脚本创建两个非超级用户。API 和任务进程使用不同凭据，平台容器为只读根文件系统，使用用户 65532 并移除 Linux capabilities。
3. `up` 先等待数据库和 API 就绪，再应用[任务进程授权](worker.sql)并启动任务。`/v1/health` 检查进程，`/v1/ready` 还检查数据库。
4. `manager` 在交互终端创建首位主管。打开 `/#/console`，以具名主管登录，创建运维、客服等员工。保持主管会话有效，执行 `bash tools/stack.sh retire-bootstrap local-demo`。脚本确认有效会话后移除初始令牌并重建 API。禁用最后一名主管会被拒绝。建议另外准备独立的主管账号并保管恢复信息。
5. 在管理台创建套餐并配置价格、设备数和配额。按[主机部署](../README.md)签发一次性凭证、纳管落地与前置，再用具名命令行配置线路。需要开放注册时，把 `FCP_SIGNUP_PLAN` 设为已存在的计划 ID，并在已签名文档中开启注册。
6. 发布员在管理台预览并确认发布签名对象。原站提供 `/oss/fastcat.json`。使用该路径时，让引导文件内的 HTTPS 域名指向反向代理后的同一路径。如果使用独立 OSS，仍须由受控分发过程将相同字节复制到每个镜像并验签。内置发布台没有云桶写入权限。

## 运维

- API 的预算和注册开关写入该环境 `api.env`，任务预算写入 `worker.env`，预算以分为单位。默认只发站内消息。任务进程默认只有内部网络，外部通知需要另行配置精确的出站访问权限。支付服务、云供应商和外部网络未在此模板中开通。
- 升级前先备份数据库、环境目录及使用的镜像，记录 `current` 中的标签，验证恢复。部署新代码时重新运行 `build` 和 `up`。数据库变更要独立评估回退兼容性。重新构建不会自动回退数据库。`down` 保留命名数据卷，不能用重新初始化代替备份恢复。
- 不要将 `*.env`、`.local`、原始转储、签名种子、临时邀请或完整 Compose 展开结果上传到仓库。数据库凭据与环境密钥需要安全备份。生产还需 TLS 终止、限流、高可用、密钥托管、监控、备份恢复和外网实测。

## 私有备份与恢复检查

在完成初始化并上线本地栈之后执行。备份操作对运行中的数据库使用 PostgreSQL 一致性转储。恢复检查只向命令返回的聚合计数写出结果，单独检查余额和佣金的逐笔记录与尾款、退款总额和发券归属。

```bash
id=$(bash tools/stack.sh backup local-demo)
bash tools/stack.sh verify-backup local-demo "$id"
```

- 每次在 `.local/stacks/local-demo/backups` 创建独立目录。完整生成后会包含 fastcat.dump 和带 SHA-256、HMAC、时间、原镜像与引导摘要的 manifest.json。仅可使用命令完整返回的标识。失败生成的半成品没有清单，不能进入恢复验证。
- 首次备份在本栈目录生成私有 backup.key。单独安全托管该密钥和安装配置，异地保存时使用加密介质和访问控制。转储本身包含敏感业务数据，当前命令没有对内容加密。HMAC 检测篡改的前提是校验密钥仍然可信。
- 恢复时使用当前安装的存储镜像启动断网、只读容器，仅在内存临时卷恢复，结束自动回收。默认 1024 MiB，可按需要设置 `FCP_VERIFY_TMPFS_MB`。权限或标签、完整性、恢复、核账任意一项失败都应停止更新，保持原库运行。旧备份的跨主版本升级须另做恢复验证。
- 恢复检查不覆盖运行中的库。生产恢复还需独立准备安装配置、应用和任务账号授权、镜像与证书，在新库恢复并复核备份时间点后的增量，按迁移验收清单批准切换。备份和检验命令不删除历史数据。
