## 托管服务器

新部署请从「服务器管理 → 服务器 → 添加服务器」接入，每台机器只安装一次。接入后可以分配前置、中继、落地和出口角色。请先阅读[服务器管理与线路发布](../docs/server-management.md)，再按下方步骤发布同一版本的签名安装包。

## 原单实例直连节点快速安装

在「套餐与定价」创建套餐。打开「线路状态 → 一键创建落地」，填写名称、唯一编号、落地公网 IP 或域名、UDP 高位端口、流量倍率，勾选授权套餐。默认直连，可展开分流规则。确认安全组和防火墙放行所选 UDP 端口。主机需要能通过 HTTPS 访问面板。

只在全新 Linux systemd 主机的可信 root Bash 终端执行面板生成的命令。凭证十分钟内有效且限一次，切勿转发或存入工单。关闭终端历史记录，使用后清空剪贴板。安装器检查架构、管理程序摘要、Agent 签名和程序自检。私钥仅在落地生成。注册成功后，控制端一次性写入线路、首个策略版本、授权套餐和直连路径。点击「完成并刷新线路」，待心跳正常后使用客户端实测。若凭证过期，可重新生成。若已注册，先运行 fcp-node logs 检查错误，避免重复安装。

原单实例安装方式下，每台主机运行一个独立实例。可用 fcp-node 进入管理菜单，或执行 fcp-node status、logs、check、restart、update、rollback。退役前先迁移要保留的线路，并确认流量已全部上报。在面板[删除原单实例和旧线路](../docs/server-management.md#删除原单实例和旧线路)后，主机上的程序需单独卸载。原单实例的前置、中继和出口继续通过「线路状态」的注册实例和配置路径管理。

### 发布安装包

从仓库根目录运行。首次在隔离签名机生成独立密钥，后续沿用，不能使用面板或 OSS 密钥。构建号必须递增。以下脚本适用于已安装 fcp-panel 的 systemd 面板，Docker 部署则将发行目录只读挂载到 API 容器并设置 FCP_NODE_DIR 指向挂载点，确保容器用户可读。

```bash
umask 077
mkdir -p .local
export FCP_NODE_SEED="$PWD/.local/node-release.hex"
test -e "$FCP_NODE_SEED" || openssl rand -hex 32 > "$FCP_NODE_SEED"
bash tools/package-node.sh 0.1.0 1 build/nodes-1
bash tools/publish-node.sh root@panel.example.com build/nodes-1
```

GitHub Actions 的 agent.yml 在 main 相关文件变更时构建两种架构。只有设置仓库变量 FCP_AGENT_RELEASE=enabled 并配置受保护环境 agent-release 的专用 FCP_AGENT_SIGNING_SEED 时才发布签名版本。保护签名环境，禁止不可信分支获取密钥。GitHub 发布与线上分发独立，签名公钥不一致的包不能替换现有节点。默认使用本地离线密钥。

# 自有主机纳管与回退

以下命令面向自有隔离环境。配置示例使用保留域名和地址，按环境替换。安装器明确面向全新 Linux systemd 主机。部署失败时保留现场，不自动删除已有凭据或主机。

## 具名命令行

完成[控制台初始化](control/README.md)后，在管理机使用具名运维账号。管理员和运维均可执行线路操作。`fastcat` 每次命令建立独立的临时签名会话，完成时发起退出请求。交互输入不回显密码。自动化运行可用受保护的标准输入管道或当前账号私有的密码文件，密码不会进入命令参数。初始化凭据与员工身份不能同时设置。

```sh
umask 077
unset FCP_ADMIN
export FCP_API=https://api.example.invalid
export FCP_STAFF=operator@example.invalid
fastcat fleet
fastcat invite -id exit-a -role exit >invite
# 安装成功并完成各角色配置后，按实际路径替换示例
fastcat line -file deploy/examples/line.json
fastcat path -file deploy/examples/path.json
fastcat diagnose
```

`FCP_API` 用真实 HTTPS 源地址。只有管理机本机回环的测试请求允许使用 HTTP。Agent 注册始终需要 HTTPS。在交互终端执行 `invite` 时把标准输出重定向到新建的私密文件。命令行不会回显邀请内容到终端。

## 控制端

1. 独立 PostgreSQL 库和最小权限的应用角色。配置 `FCP_DB`、独立随机的 `FCP_SEED` 与 `FCP_CA_SEED`（各 32 字节十六进制），还有高熵 `FCP_ADMIN`。三项机密分别生成并妥善备份，不能互换。启动 `server -listen 127.0.0.1:8080`，启用 HTTPS 入口。管理 API 仅开放给运维网络。
2. 安装机密与制品签名分离。把 `fastcat` 和经过独立确认的制品公钥预置在主机。不要信任与不明制品一同下载的公钥。构建主机离线签署时使用 `fastcat sign -component agent -os linux -arch arm64 -version 0.1.0 -build 1 -file agent -export-public release.pub < release-seed > agent.json`。正式签发使用独立签名环境。公钥首次导出后无需再次指定导出参数。
3. 管理机设置 `FCP_API` 与 `FCP_STAFF`，使用 `umask 077`，再使用 `fastcat invite -id exit-a -role exit > invite`。凭据仅能注册该角色一次。使用受保护的通道传给目标主机，失效后重新生成。控制端不接收主机私钥。
4. 在新主机设置 `FCP_API` 为控制端的 HTTPS 地址。以管理员身份运行 `sh deploy/agent.sh ./fastcat ./release.pub ./agent ./agent.json < invite`。程序使用无特权服务账号运行，高位端口即可。输入文件用后安全清理。日常使用 `fastcat install -file next-agent -manifest next.json -public-key /opt/fastcat/release.pub`。恢复已验证的上个版本使用 `fastcat rollback -public-key /opt/fastcat/release.pub`。不要把管理员令牌或签名种子交给 Agent。

## 线路

- `fastcat validate -file deploy/examples/exit.json` 仅检查语法和实际策略。`fastcat apply -file deploy/examples/exit.json` 才下发。先部署落地再部署中继和前置。每个角色独立目录、身份和端口。私有 CA 的主机名规则是 `<ID>.<role>.agents.fastcat.invalid`。入口地址与落地身份分开配置。每个修订必须递增，相同修订只能重复相同内容。
- 先创建套餐。用 `fastcat line` 和 `fastcat path` 分别提交填写好的 line.json 和 path.json。经过隧道时路径依次填写前置、中继、落地。路径发布时锁定每一跳修订，变更后重新核对和提交路径。`fastcat fleet` 查看主机，`fastcat diagnose` 查询每条线路的各跳版本和心跳。
- 普通分流按优先级升序匹配。规则动作支持 `deny`、`direct`、`exit:<出口名>`。指定出口必须配置同名 outlets 条目并使用平台主机身份双向认证。出口只接受已解析的 IP，二次检查自身策略，不能再转发给其他出口。配置 DNS 时填写可访问的 IP 和端口。本机地址及内网受保护，测试中仅显式授予单个回环地址。
- 当前版本的安装脚本使用本机 systemd 存活和进程自检，业务是否可以接流量另由控制端版本和探测结果决定。观察到回退时先修正失败原因，再提交新修订。不要跳过健康检查或直接改数据库。
