# 主站安装、分域、升级与回退

用于单机隔离部署。一个环境包含 API、编译后的官网与管理台、后台任务和 PostgreSQL 17。控制台地址默认是 `http://127.0.0.1:18080/#/console`。只在主机回环开放 API 端口。任务进程和数据库均不发布端口。原生应用使用 HTTPS，手机上的回环地址指向手机本身。

管理员可按[数据库备份与系统任务指南](backups.md)配置加密备份、Google Drive 和对象存储。

## 预编译安装（新站点）

Linux AMD64 或 ARM64 需要 Bash、Docker、支持 `up --wait` 的 Docker Compose、Python 3、OpenSSL、flock、GNU tar 和 coreutils。远程下载还需 curl。使用有 Docker 访问权限且能写入安装目录的同一账号操作。目标机无需源码、Go、Node.js 或 npm。安装器按需拉取 PostgreSQL 17 与 PHP 8.4 基础镜像，在本地组装镜像。离线环境先载入这两个镜像。

准备客户端使用的公开 `bootstrap.json` 和通过可信渠道核对过的面板发布公钥 `release.pem`。客户端签名私钥和面板发布私钥都留在签名环境。默认站点名为 fastcat，安装目录为 `/opt/fastcat/fastcat`。通过 `FCP_PANEL_HOME` 更改父目录。设置 `FCP_STACK_PORT` 可修改首次安装的回环端口。

### GitHub 快速安装

新站在 Linux 交互终端执行以下命令。需要 Bash 和 curl。缺少依赖时使用 root，根据提示确认安装。

```bash
bash -c "$(curl -fsSL https://raw.githubusercontent.com/fastcat920/FastCat-Platform/main/deploy/get-panel.sh)"
```

主分支入口通过 GitHub HTTPS 获取，内置面板公钥。它自动查找最新稳定面板，先验证安装器签名，再运行 quick。首次获取入口依赖对 GitHub 和该分支的信任。高安全环境可独立审查并保存引导脚本，后续运行本机副本。执行 `bash get-panel.sh --verify-only` 仅下载和验签，不安装。默认站点 prod。已有站点请使用下文 upgrade。

入口识别 AMD64 和 ARM64。Ubuntu 22.04/24.04、Debian 12/13、CentOS Stream、Rocky Linux、AlmaLinux 和 RHEL 9/10 可按提示补齐基础工具与 Docker，需可用的软件源和 systemd。已有 Docker 优先复用，Debian 12 发行版自带 Docker 缺少新版 Compose 时请先手动补齐插件。其他 Linux 请先准备上述依赖。仅验签模式需预装 OpenSSL 和 Python 3。默认从 GitHub 最近 100 条发布记录中挑选版本号最高的稳定 panel-v 版本，忽略 Agent、草稿和预发布。可设置 FCP_PANEL_VERSION=0.1.5 指定版本。安装器固定发布公钥指纹并验证签名清单及安装包，安装器自身必须在运行前校验。

- 新版 quick 和 setup 在缺少公开配置时自动初始化，无需输入路径。保留原客户端时，安装前可通过 FCP_OSS_BOOTSTRAP 或脚本旁的 bootstrap.json 复用原文件。安装后也可登录「客户端基础配置 → 基础设置 → 客户端引导配置（V1）」核对站点、导出配置，或在自动生成站点首次发布前一次性导入原文件。数据库中的导入记录优先于初始文件，请随数据库备份并另存导出的配置。旧签名私钥仍由原签名环境保管，导入不会恢复历史发布或 V2。无域名时使用占位地址，须先导入正式配置再接入客户端。
- 新站的 identity 目录含公开 bootstrap.json、配置草稿 document.json 与私密 seed.b64。立即将私钥移到离线签名环境，按下文签名发布。严禁将私钥放到网站目录或上传 GitHub。仅安装面板不会发布客户端配置。
- 已有反向代理时拒绝自动 HTTPS。新服务器先解析域名、开放 TCP 80/443，再选择 Caddy。它使用 Docker host 网络，证书存入独立卷，容器独立于面板启停。若验证失败，请查看 docker logs fcp-prod-https 以及 DNS、防火墙配置。面板本机端口默认 18080。
- 首次管理员登录后自动停用临时凭据并创建本地备份。已有站点请使用 upgrade。


### 交互安装（推荐）

将与客户端配套的公开 bootstrap.json 放在安装脚本旁边。按下文准备签名发布包，先用独立核验过的公钥验证脚本，再在服务器终端运行以下命令。可使用发布目录中的 release.pem 配合从可信渠道取得的公钥 DER SHA256 指纹（64 位小写十六进制，环境变量 FCP_PANEL_KEY_SHA256），也可以直接指定可信公钥路径。

```bash
export FCP_PANEL_PUBLIC_KEY=/etc/fastcat/release.pem
openssl dgst -sha256 -verify "$FCP_PANEL_PUBLIC_KEY" -signature install-panel.sh.sig install-panel.sh &&
  bash install-panel.sh check prod &&
  bash install-panel.sh setup prod
```

check 检查依赖、Docker、配置基础字段、站点、数据卷和端口，不创建站点。setup 可单独运行，输入域名或留空，安装完成后按提示创建管理员。域名只用于生成站点目录中的 Caddyfile.example。配置 DNS、合入 Caddy 配置并确认 HTTPS 可用后，登录管理台，等待首次本地快照完成。管理员创建失败时直接执行站点目录中的 fastcat manager，无需重装。

### 非交互安装


从同一个 `panel-vX.Y.Z` Release 下载 `install-panel.sh`、`install-panel.sh.sig`、`SHA256SUMS`、`SHA256SUMS.sig` 和本机架构的压缩包，放在同一目录。先验证安装脚本，再执行安装。下面以站点 prod 为例。

```bash
export FCP_OSS_BOOTSTRAP=/etc/fastcat/bootstrap.json
export FCP_PANEL_PUBLIC_KEY=/etc/fastcat/release.pem
openssl dgst -sha256 -verify "$FCP_PANEL_PUBLIC_KEY" -signature install-panel.sh.sig install-panel.sh &&
  bash install-panel.sh install prod
```

也可仅下载并验证脚本，设置 `FCP_PANEL_SOURCE` 为该版本公开 HTTPS 下载目录或本地目录，由脚本下载并验证清单及匹配的安装包。私有仓库请先通过已授权的下载工具获取文件。设置 `FCP_PANEL_VERSION` 可指定必须匹配的版本号。若需分发 Agent，可在安装前设置 `FCP_STACK_AGENT_DIR` 指向独立签名的双架构目录。

```bash
fc=/opt/fastcat/prod/fastcat
"$fc" status
"$fc" manager
# 使用具名管理员登录即可
```

从 0.1.4 起，预编译安装和升级在首次管理员登录事务中停用临时凭据。升级时已有有效管理员会话也会触发。默认 root 站点通过 systemd 服务 fastcat-init-prod 等待，移除 api.env 中的临时凭据，重建 API 容器并生成本地快照。API 可能短暂重连。失败约两分钟后重试。系统设置 → 数据库备份显示进度。定时及云端备份仍单独配置。

非默认目录或无 systemd 时使用后台进程，主机重启后如仍未完成，执行站点目录内的 ./finish-setup。日志见 initialization.log 或 journalctl -u fastcat-init-prod。手工源码部署仍按下文操作。

### 更新与恢复

在新版下载目录中使用原站点保存的公钥验证安装脚本。安装器拒绝重复安装、相同版本和降级安装。升级先做数据库快照并在独立环境恢复验证，再更新应用和 Worker。保留站点私有目录、数据库卷和已部署的 Agent。

```bash
openssl dgst -sha256 -verify /opt/fastcat/prod/release.pem -signature install-panel.sh.sig install-panel.sh &&
  bash install-panel.sh upgrade prod
# 需要时，确认数据库兼容后回退应用镜像
/opt/fastcat/prod/fastcat rollback
```

`rollback` 不倒退数据库、发布工具或已安装版本号。离线保存站点的 `.local/stacks/prod`、公钥与数据库备份。异常中断时先检查状态和日志，保留原卷及私有目录。若首次安装已初始化但未生成镜像，可用 `fastcat build`、`fastcat up` 继续。若升级失败，修复原因后可在已核验的 `releases/<版本>` 目录执行 `bash tools/stack.sh upgrade prod`，成功后将站点 current 软链切向该目录。既有源码站点继续走下方原升级流程，不能用 install 覆盖。

### 构建与发布

GitHub Actions 中手动运行 FastCat Panel，选 main 和三段数字版本号。默认只生成候选包，并在 Linux 上使用临时密钥测试拒绝篡改、首次安装、重复保护、模拟升级、回退和就绪检查。正式发布需在 panel-release 环境中配置独立的 RSA PEM 私钥 `FCP_PANEL_SIGNING_PEM`，并选中 publish。发布为独立的 panel-v 版本，不覆盖 Agent 最新版本。首次发布前通过可信渠道分发对应公钥。

本地执行 `bash tools/package-panel.sh 1.0.0` 生成 `build/panel-1.0.0`。将 `deploy/install-panel.sh` 复制到包目录后，在 Linux 运行 `bash tools/test-panel-package.sh build/panel-1.0.0`。本地构建产物默认未签名，不能直接用于正式安装。

## 从源码部署的准备

从仓库根目录运行。需要 Go 1.26、Node.js 与 npm、Python 3、Bash、tar、sha256sum 或 shasum、Docker、支持 `up --wait` 的 Compose 和匹配架构的 `postgres:17-alpine`、`php:8.4-cli-alpine` 本地镜像。首次构建前执行 `docker pull postgres:17-alpine` 和 `docker pull php:8.4-cli-alpine`。也可通过 `FCP_PHP_IMAGE` 指定已验证的 PHP CLI Alpine 镜像摘要。构建会离线检查云资源模块所需的 PHP 和扩展。可将 `FCP_POSTGRES_IMAGE` 指向已验证并下载的 PostgreSQL 17 Alpine 镜像摘要。若 Docker 没有 Compose 插件，脚本也会查找 `build/tools/docker-compose` 和 PATH 中的 `docker-compose`。

先按[原生端配置](../../docs/native.md)生成引导文件。将同一份公开 `bootstrap.json` 交给部署机和所有客户端构建机。离线签名私钥保留在签名机。

如需启用[桌面自动更新](../../docs/desktop-update.md)，在初始化前设置独立的 `FCP_UPDATE_PUBLIC_KEY`。已有站点使用 `bash tools/stack.sh update-key local-demo` 写入公钥，再按本页升级流程让 API 重新加载。公钥要和客户端内置值一致。

```sh
umask 077
export FCP_OSS_BOOTSTRAP="$PWD/.local/oss/bootstrap.json"
export FCP_STACK_PORT=18080
# 如需同时开放服务器接入，在 install 前把 FCP_STACK_AGENT_DIR 设为已签名的双架构包目录。
bash tools/stack.sh install local-demo
bash tools/stack.sh status local-demo
curl --fail http://127.0.0.1:18080/v1/ready
bash tools/stack.sh manager local-demo
```

`install` 依次完成 `init`、可选的 `agents`、`build`、`up`。仅用于首次部署，已有安装目录或同名数据卷时停止。分步执行时每一步都带同一个站点名。若安装中断，保留原目录和数据卷，从未成功的一步继续。

1. `init` 校验公开引导文件，然后创建 `.local/stacks/local-demo`。顶层目录权限为 0700，私密文件为 0600。重复初始化会失败，防止意外替换已有凭据。站点名须为 3 至 31 个小写字母、数字或短横线，以字母开头。
2. `build` 检查接口契约、打包网页，针对 Docker 宿主的 x64 或 ARM64 构建服务程序。数据库初始化脚本创建两个非超级用户。API 和任务进程使用不同凭据，平台容器为只读根文件系统，使用用户 65532 并移除 Linux capabilities。
3. `up` 先等待数据库和 API 就绪，再应用[任务进程授权](worker.sql)并启动任务。`/v1/health` 检查进程，`/v1/ready` 还检查数据库。
4. `manager` 在交互终端创建首位主管。打开 `/#/console`，以具名主管登录，创建运维、客服等员工。保持主管会话有效，执行 `bash tools/stack.sh retire-bootstrap local-demo`。脚本确认有效会话后移除初始令牌并重建 API。禁用最后一名主管会被拒绝。建议另外准备独立的主管账号并保管恢复信息。
5. 在「会员业务 → 套餐管理」创建未上架套餐，配置价格、设备数和配额。在「网络管理 → 服务器」接入落地及可选前置，在「线路管理」部署、授权并诊断。确认授权后再上架。注册开关需与签名配置一致。在「系统设置 → 注册设置」开启赠送前，目标套餐要有启用的线路。
6. 发布员在管理台预览并确认发布签名对象。原站提供 `/oss/fastcat.json`。使用该路径时，让引导文件内的 HTTPS 域名指向反向代理后的同一路径。如果使用独立 OSS，仍须由受控分发过程将相同字节复制到每个镜像并验签。内置发布台没有云桶写入权限。

## 运维

- API 的预算和注册开关写入该环境 `api.env`，任务预算写入 `worker.env`，预算以分为单位。默认只发站内消息。任务进程默认只有内部网络，外部通知需要另行配置精确的出站访问权限。支付服务、云供应商和外部网络未在此模板中开通。
- 更新已有站点前，安全保存安装目录和现有镜像，记录 `current` 与 `previous`。单站点同一时间只执行一次维护命令。`bash tools/stack.sh upgrade local-demo` 先备份并实际恢复验证，再构建并切换 API 与任务进程。两项健康后才更换当前标签。`bash tools/stack.sh rollback local-demo` 也要先完成备份验证，再切回上次成功镜像。成功后保留切换前的标签，可再次切回。两条命令都保留原数据库容器和数据卷。
- 单独 `build` 仅准备候选镜像，`up` 可能应用候选，二者不执行自动备份。切换若在部分容器启动后中断，检查 `status` 和容器日志。恢复正确配置后再次 `up`。若要恢复切换前的应用，先隔离未成功的 `candidate` 文件再 `up`，确认运行版本与 `current` 一致。勿将 `rollback` 当成撤销数据库变更的命令。回退前须验证旧二进制可读写当前表结构。涉及破坏性表变更时另定恢复方案。
- `down` 只停止本环境并保留命名卷。官网与 API 更新不重启已接入服务器。Agent 升级请在服务器页选定小批机器，核实版本、连接和计量后再扩大。
- 不要将 `*.env`、`.local`、原始转储、签名种子、临时邀请或完整 Compose 展开结果上传到仓库。数据库凭据与环境密钥需要安全备份。生产还需 TLS 终止、限流、高可用、密钥托管、监控、备份恢复和外网实测。
- `bash tools/test-stack.sh` 创建随机临时环境。它检查启动、权限、具名登录、初始凭据停用、发布去重、HTTP 缓存验证和重建后持久化，最后仅回收本轮隔离实例、测试密钥与临时卷。

## 私有备份与恢复检查

在完成初始化并上线本地栈之后执行。备份操作对运行中的数据库使用 PostgreSQL 一致性转储。恢复检查只向命令返回的聚合计数写出结果，单独检查余额和佣金的逐笔记录与尾款、退款总额和发券归属。

```bash
id=$(bash tools/stack.sh backup local-demo)
bash tools/stack.sh verify-backup local-demo "$id"
```

- 新备份在同一只读快照中执行 `pg_dump` 和[业务表清单](inventory.sql)。恢复验证在独立库逐表核对行数和内容摘要，再校验业务总账。未包含逐表清单的旧格式备份不可作为自动升级的验证依据。先在当前版本重新备份。
- 每次在 `.local/stacks/local-demo/backups` 创建独立目录。完整生成后会包含 fastcat.dump 和带 SHA-256、HMAC、时间、原镜像与引导摘要的 manifest.json。仅可使用命令完整返回的标识。失败生成的半成品没有清单，不能进入恢复验证。
- 首次备份在本栈目录生成私有 backup.key。单独安全托管该密钥和安装配置，异地保存时使用加密介质和访问控制。转储本身包含敏感业务数据，当前命令没有对内容加密。HMAC 检测篡改的前提是校验密钥仍然可信。
- 恢复时使用当前安装的存储镜像启动断网、只读容器，仅在内存临时卷恢复，结束自动回收。自动读取当前数据库大小，按两倍加 512 MiB 向上取整到 256 MiB，至少 1024 MiB。超过主机可用内存的 75% 时停止自动验证，不切换版本。旧备份与当前库大小差异较大或使用远程 Docker 时，可评估后显式设置 `FCP_VERIFY_TMPFS_MB`。权限或标签、完整性、恢复、核账任意一项失败都应停止更新，保持原库运行。旧备份的跨主版本升级须另做恢复验证。
- 恢复检查不覆盖运行中的库。生产恢复还需独立准备安装配置、应用和任务账号授权、镜像与证书，在新库恢复并复核备份时间点后的增量，按[迁移验收清单](../../docs/phase-6.md)批准切换。备份和检验命令不删除历史数据。

## 接入与分发 Agent

按[服务器部署说明](../README.md)在受控签名环境生成公开分发目录。生产环境请用现有的 Agent 发布密钥。分发目录之外保管本机签名材料。

```sh
bash tools/stack.sh agents local-demo /path/to/signed-agent-directory
bash tools/stack.sh up local-demo
curl --fail http://127.0.0.1:18080/agent-dist/managed/sha256
```

首次暂存前请独立核实分发目录的来源、安装脚本摘要和 `release.pub` 指纹。目录内的公钥本身无法证明分发来源。脚本只接受 `install.sh`、公钥和 amd64、arm64 双架构的一组文件。两份发布清单和二进制须通过核验。后续更新必须使用相同公钥和更高构建号。`up` 对传入分发卷的文件再次核对摘要。已有同名构建若内容不同，停止操作并排查存储差异。API 只读挂载。仅替换分发包不会把旧机器重新注册，也不会自动触发远端升级。

## 独立域名与迁移

同一站点可直接使用根地址、`/#/member` 与 `/#/console`。在「系统设置 → 平台设置」登记的地址用于生成链接。设置不会修改 DNS、申请证书、切换代理或更改已签名的客户端 API。更改前先完成域名、TLS 和入口验证。

| 用途 | 配置键 | 域名提供的内容 |
| --- | --- | --- |
| 官网 | website | 网页、公开信息、商店和正式下载。访客在会员入口建立会话，登录后可接续 |
| 会员 | member | 网页、登录、个人业务、会话和支付结果页 |
| 管理 | admin | 网页、员工登录、管理接口和托管安装脚本摘要。可单独放到内网 |
| 客户端 | api | 设备登录与会员业务、线路授权、健康检查和签名配置 |
| 服务器 | agent | 安装包下载、注册和 Agent 通信 |
| 支付 | payment | 支付通知、退款回执和用户返回。回跳只定位订单，金额及状态以核验后的服务端记录为准 |

分域时，复制[域名配置示例](origins.example.json)，将占位值换成与平台设置一致的 HTTPS 源地址，不附加路径、查询参数或结尾斜杠。允许多个用途绑定同一域名，开放范围取并集。每个边缘进程只需要它所服务的用途。即使省略平台设置中的 Agent 地址而沿用 API 域名，也要在网关将 `agent` 绑定到该域名。不要让公开域名同时具有 `admin` 用途。

```sh
# 从仓库根目录执行，网页产物会编入 edge
(cd apps/web && npm ci --ignore-scripts --no-fund --no-audit && npm run build)
go build -tags web -trimpath -o build/edge ./cmd/edge
build/edge -listen 127.0.0.1:8081 -origins /path/to/origins.json \
  -upstream http://127.0.0.1:18080
```

- 在经批准的 TLS 终止代理后运行 edge，向 `127.0.0.1:8081` 传递原始 Host、路径、签名所用请求头和支付查询串。外层代理按已配置域名校验 TLS 主机与 Host，限制管理入口的来源。不要让公网直接到达上游端口。边缘进程没有数据库或签名凭据。
- **迁出官网**时，独立主机运行 edge，只配置需要的入口，固定上游改为可验证证书的受控 HTTPS 地址，保持原 Host。上游须能处理所有相应接口，不能绕回本机边缘进程。会员入口保持原域名。会话保存在原始浏览器来源中，直接更换会员域名可能需要重新登录。
- **迁出 API**时，携带同一套部署标识、授权签名种子、CA、支付和任务配置，先对新实例完成就绪检查。保留旧 API 和 Agent 地址，经代理更换上游。若修改对外 API 地址，先向受支持的客户端发布新的签名配置并保留旧域名的兼容期。已安装 Agent 仍需原注册地址可达。
- **迁出数据库**时，在单独环境恢复备份，建立原数据库角色、对象所有权和任务权限。切换窗口暂停写入，收齐支付和用量回执，补齐尾差并比对库存、授权和流水。同步调整 API 与任务进程的 `FCP_DB`，新库使用受限私网及经过验证的 TLS。一次只允许一套写入方。内置 Compose 的备份和授权命令始终针对同栈数据库，换到外置库后需改用该库的备份、授权及恢复流程。
- 各次变更分别验证登录、设备授权、既有订单、旧 Agent 心跳、实时收发与增量计费。若发现权限扩大、支付重复、流量偏差或下载校验失败，暂停扩大范围，保留已有交易。数据库恢复与跨系统回填参见[迁移演练](../../docs/phase-6.md)。

## 下载发布

管理后台在「版本发布」填写更新说明、版本、构建号与 HTTPS 地址，详见[面板发布流程](../../docs/distribution.md)。官网与会员中心读取 `GET /v1/public/downloads`，每 60 秒刷新，标签页从隐藏变为可见时也会刷新。直装包在发布时自动计算摘要，Apple 链接校验域名与路径，需要自行确认商店已上架。已由面板接管的平台暂停或撤回后，不会切回旧签名清单。

以下核验流程适用于尚未由面板接管的旧签名清单。

- 灰度与 TestFlight 不进入正式下载。候选版本未通过时保留仍有有效签名且通过校验的上一正式版本。若无可用记录，隐藏该下载。撤下平台清除该平台的公开核准记录。重发相同构建不能替换文件内容。
- 主站启动、发布及定时检查会安排任务。成功后约 12 小时复核，失败后约 10 分钟再试，超过 24 小时未成功复核的记录不再提供。为实际下载预留带宽，直链需要允许服务端直接通过 HTTPS 读取，不能依赖登录、内网地址或重定向。多副本通过数据库租约协调。
- Apple 渠道按分享链接中的商店 ID 与地区查验 [Apple Lookup API](https://developer.apple.com/library/archive/documentation/AudioVideo/Conceptual/iTuneSearchAPI/LookupExamples.html)。链接未标地区时默认美国区。公开目录只核对可见版本和平台，不证明内部构建号、公证或设备安装成功。上线前还要在目标地区和实际设备复验。

## 设备网络归属

API 在本地读取 [DB-IP City Lite](https://db-ip.com/db/download/ip-to-city-lite) 和 [ASN Lite](https://db-ip.com/db/download/ip-to-asn-lite)（CC BY 4.0）。Compose 的独立 `geo` 卷保存数据库，首次启动和以后每 12 小时检查当月版。只有缺少新版本时才会下载两个公开文件。解压、校验和样本查询均通过后才切换，失败保留上一次可用版本。预留至少 1 GiB 可写空间。仅允许离线导入时，在栈环境将 `FCP_GEO_AUTO=0`，将兼容的双栈 `city.mmdb` 和 `asn.mmdb` 放入该卷，文件用原子替换，勿原地覆盖映射中的文件。独立 server 使用 `FCP_GEO_DIR` 指向数据库目录，`FCP_GEO_AUTO=1` 启用自动下载，留空目录变量关闭识别。

- 互联网直连使用 TCP 对端。反向代理部署必须在 API 的 `api.env` 设置 `FCP_DEVICE_PROXIES`（逗号分隔的直属代理 CIDR，优先单地址 /32 或 /128），只允许实际的代理端点访问上游。Docker 端口映射时按容器内实际看到的网关地址配置。未配置信任关系的私网来源显示「未识别」。不要把所有局域网或公网列为可信代理。
- 最外层 TLS 代理须**覆盖** `X-Forwarded-For` 为实际来访地址。可信多跳代理按顺序附加直接上游。若使用 `cmd/edge`，同样为 edge 设置 `FCP_DEVICE_PROXIES` 指向受控的 TLS 终止代理（同机例如 `127.0.0.1/32`）。edge 清理外部头，仅对带设备签名的请求转交解析后的单个地址。使用 CDN 时将 CDN 地址范围与回源访问限制配套维护。不要接受客户端自报 IP。
- 仅在验证设备会话后记录最近一次网络的近似地区、网络组织和时间，不记录定位坐标、原始 IP 或网络切换轨迹。有效 VPN 授权期间保留连接前记录，断开后的刷新可能等到授权到期。代理、企业出口和移动网络的归属可能与设备所在地不同。设备移除将删除该设备的网络资料。数据未就绪不影响登录和连接。

### 独立面板与反向代理

采用 `fcp-api.service` 的主机可用 systemd 覆盖配置指定独立缓存目录。下面仅适用于同机反向代理通过 `127.0.0.1` 访问 API 的情形，实际入口不同要替换可信地址。若入口直接对公网提供服务，省略代理变量。

```ini
[Service]
StateDirectory=fastcat-geo
StateDirectoryMode=0700
Environment=FCP_GEO_DIR=/var/lib/fastcat-geo
Environment=FCP_GEO_AUTO=1
Environment=FCP_DEVICE_PROXIES=127.0.0.1/32
```

应用服务配置前，先核对已有的 EnvironmentFile 和服务写入限制。安装新的面板服务后按常规维护流程重新加载并重启 API。Compose 模式把代理变量放入 `api.env`，`FCP_GEO_AUTO` 由运行 Compose 的栈环境传入。更新后的面板可与旧 Agent 并行工作。新落地 Agent 在面板声明支持时随心跳提交仍有连接的授权编号，旧 Agent 的有效授权在设备统计中显示「状态未知」。仅有授权不能证明正在连接。

**验收步骤**　进入「会员业务 → 设备统计 → 地区与运营商」，核对离线库版本及覆盖量。用已登录的新客户端在未连接 VPN 时打开设备管理，核对最近网络与本地接入网络是否相符。连接后等待落地端一次正常心跳，刷新后台统计，检查连接状态、设备详情及地区。设备筛选每页 30 条，地区和运营商各按最近活跃设备为同一用户归属一次。设备列表为空时先确认该账号已通过原生客户端发起已签名请求。数据库就绪但归属均未识别时，检查直接对端与代理信任链、转发头是否被覆盖、是否有尚未失效的 VPN 授权，以及目录权限。

**历史与隐私**　趋势自更新后开始累计。使用北京时间，以设备、平台、日期记录当日活跃过的小时，按分钟采样已确认的在线会话，每小时按平台保存在线人数和设备数的峰值。总数另行跨平台去重。保留最近 90 个自然日。未采样与实测为零分别显示，部分落地端心跳缺失时确认在线人数为下界。历史表不保存 IP、地区、运营商、请求明细或访问目标。普通汇总刷新不生成操作日志，个人明细、带关键词的搜索和拒绝访问仍按项目规则审计。数据库备份按既有备份策略单独保留。

### Linux 管理菜单

使用 root 在默认 /opt/fastcat 下安装或升级后可在任意目录运行 `fastcat`。已有同名文件时不会覆盖，其他站点可用 `fastcat-站点名` 或安装目录内的 `./fastcat`。自定义目录或非 root 站点使用绝对路径。原命令继续可用，完整列表见 `fastcat --help`。

- 菜单展示当前发行目录版本和 API 就绪状态。回退应用不会回退发行目录版本。更新会查找 GitHub 面板稳定版，使用本站已保存的公钥验签，按原流程备份和升级。
- 端口修改仅改变本机回环端口。自动部署的 Caddy 会同步重载，外部代理须自行改上游。显示的域名来自安装记录。
- 密码重置限已启用管理员，会同步修改关联会员密码并撤销会话。输入内容不回显。
- 恢复限本站可完整验证的本机快照。确认后先在独立数据库准备，暂停服务并备份当前数据，再切换。密码回到备份时状态，登录需重新建立。原数据库保留为 previous_ 加随机后缀，请核对磁盘空间。请另行核对快照之后产生的支付、云端任务、密钥及外部配置。应用回退不会恢复数据库。
