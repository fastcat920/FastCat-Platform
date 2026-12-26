# 桌面端更新与连接恢复

适用于 FastCat 的 Windows、Linux 和 macOS 直装版。Mac 商店版由 App Store 或 TestFlight 更新。

## 发布人员日常操作

1. 打开「内容与发布 → 版本发布 → 发布版本」。选择目标平台与[发布模板](distribution.md#发布模板)，填写三段版本号、递增构建号、更新说明和每个架构对应的 HTTPS 下载直链。版本号可以相同，发新包必须增加构建号。
2. 检查「自动安装并重启应用」。配置更新公钥且支持自动安装的直装版本会默认勾选。面板会读取安装包和同名签名。例如下载地址以 `FastCat.exe` 结尾，签名地址就以 `FastCat.exe.fcp.json` 结尾。两份文件均须允许直接读取，无登录、查询参数或重定向。建议安装包使用 `application/octet-stream`，签名文件使用 `application/json`。面板会拒绝被标记成文本或经服务器压缩传输的安装包，自动计算大小、摘要并复核签名。
3. 日常更新从 20% 开始，重要更新从 5% 开始，紧急修复全量发布并默认要求所有低于目标构建号的版本升级。在「高级设置」调整灰度、提醒、自动扩量、异常暂停和定时发布。定时计划按平台保存，每个平台最多一个，支持在「当前版本」取消。到期前不会改变现有下载链接。
4. 在「更新健康」查看下载、校验、安装、回退、连接恢复和近期异常，在「发布记录」核对人工与自动操作。强制更新仅适用于全量发布，低于最低可用构建号的用户需要更新。首次接入应先验证旧用户可以顺利升级，再提高最低可用构建号。
5. 发现问题可暂停或撤回。暂停立即停止后续分发并清除强制门槛。恢复时复核文件，恢复暂停前的比例和最低版本。撤回后同平台的旧配置不会重新启用该版本。暂停和撤回会取消该平台待发布的计划。已启动安装的设备由本机安装器完成该次事务，不能远程强制降级。修复已安装版本要发布更高的构建号。

官网、会员中心及文档可以使用 `/v1/public/downloads/{platform}/{arch}`，如 `/v1/public/downloads/windows/x64`。灰度期间保留上一份可公开的全量包，全量后切换，暂停或撤回后停用该平台的动态地址。外部固定直链需要在文件托管处另行下架。

版本、说明、下载地址和更新策略由面板直接提供，无需发布 OSS 版本清单。原有签名基础配置仍负责确定受信 API 地址和功能开关。镜像短暂不可用且缓存仍有效时可以继续从面板读取版本。客户端在下载和交给安装器前都要重新获取面板版本，无法确认时暂停本次操作，保留当前应用。

## 首次开启自动更新

旧版程序需要先通过原下载渠道安装一次含更新器和公钥的客户端。老面板和未配置更新公钥的环境仍可用手动下载方式。自动安装包签名不通过时客户端拒绝使用该文件。

### 一次性准备

在项目根目录的离线构建环境执行。密钥目录使用仓库外的私密位置，示例路径请按实际环境调整。仅首次生成密钥，重装构建环境时恢复备份。

```bash
set -euC
umask 077
keys="$HOME/.fastcat-releases"
mkdir -p "$keys"
go run ./cmd/fcp-update-sign -generate "$keys/update.seed" > "$keys/update.pub"
go run ./cmd/fcp-update-sign -generate "$keys/sparkle.seed" > "$keys/sparkle.pub"
```

重新导出已有密钥的公钥可用 `go run ./cmd/fcp-update-sign -public < "$keys/update.seed"`。更新、Sparkle 和基础配置使用不同的密钥。只将 `update.pub` 的内容作为面板 `FCP_UPDATE_PUBLIC_KEY`。两份种子均保存在构建环境的受保护存储中，不能放到面板、官网、客户端或代码仓库。

已有主站在部署机中执行以下命令，示例 `local-demo` 代指现有站点名。命令只更新该站点的 API 环境文件，随后按[主站升级与回退](../deploy/control/README.md)切换 API。新建站点可在安装前设置同一个环境变量。轮换公钥前要先解决存量客户端的信任迁移，直接更换面板公钥会导致旧客户端无法验签。

```bash
export FCP_UPDATE_PUBLIC_KEY="$(cat /path/to/update.pub)"
bash tools/stack.sh update-key local-demo
```

### 每次构建

以下示例从仓库根目录运行。`FCP_OSS_BOOTSTRAP` 指向现有发布环境的**公开引导文件**。构建号按平台递增，同平台同一次发布的各架构使用相同版本和构建号。每次使用独立的成品目录，避免覆盖旧文件。

```bash
set -eu
keys="$HOME/.fastcat-releases"
export FCP_OSS_BOOTSTRAP=/path/to/bootstrap.json
export FCP_UPDATE_PUBLIC_KEY="$(cat "$keys/update.pub")"
export FCP_VERSION=1.2.0 FCP_BUILD=120
out="$PWD/build/releases/$FCP_BUILD"
mkdir -p "$out"
```

#### Windows

```bash
bash tools/desktop.sh windows amd64
cp build/native/windows-amd64/FastCat.exe "$out/FastCat.exe"
```

先用发布证书完成 Authenticode 签名和时间戳，再对**最终文件**签名。独立 EXE 必须是 FastCat 应用本体。客户端会校验 Windows 信任链、Go 应用路径和目标架构。

```bash
go run ./cmd/fcp-update-sign -platform windows -arch x64 -format exe \
  -version "$FCP_VERSION" -build "$FCP_BUILD" -file "$out/FastCat.exe" < "$keys/update.seed"
```

ARM64 将构建参数 `amd64`、签名架构 `x64` 都改成 `arm64`，文件另存到相应的架构子目录。

#### Linux

使用 Docker 的 GTK 验收镜像及 [AppImage 打包工具](https://github.com/AppImage/appimagetool)。首次构建镜像和下载固定校验值的工具需要网络。生成的应用依赖目标机器的 GTK 4、Secret Service 和 `secret-tool`。

```bash
docker build -t fcp-gtk-lab:17 - < deploy/Dockerfile.gtk-lab
docker build --pull=false -t fcp-appimage-lab:17 - < deploy/Dockerfile.appimage-lab
bash tools/appimage.sh amd64
mv build/native/linux-amd64/FastCat.AppImage "$out/FastCat.AppImage"
go run ./cmd/fcp-update-sign -platform linux -arch x64 -format appimage \
  -version "$FCP_VERSION" -build "$FCP_BUILD" -file "$out/FastCat.AppImage" < "$keys/update.seed"
```

首次将 `FastCat.AppImage` 放在归当前普通用户所有且组和其他人不可写的目录。文件须有执行权限。更新器会校验 AppImage 类型与架构。若指定 `-os`，Linux 以运行内核版本比较。

#### macOS 直装版

支持 macOS 12 及以上。使用 Go 1.26.x、Xcode、XcodeGen 和 Developer ID Application 证书。`FCP_DEV_TEAM` 和 `FCP_SIGN_APP` 填写已配置的团队标识和完整签名身份，关闭商店版构建选项。构建脚本校验 [Sparkle 2.10.1 发行包摘要](https://github.com/sparkle-project/Sparkle/blob/2.10.1/Package.swift)，只有直装目标链接此框架。

```bash
unset FCP_MAC_TUNNEL FCP_LAB_DIR FCP_DESK
export FCP_MODE=Release FCP_MAC_ARCH=arm64
export FCP_DEV_TEAM="YOUR_TEAM_ID"
export FCP_SIGN_APP="Developer ID Application: Your Company (YOUR_TEAM_ID)"
export FCP_SPARKLE_PUBLIC_KEY="$(cat "$keys/sparkle.pub")"
export FCP_SPARKLE_KEY_FILE="$keys/sparkle.seed"
bash tools/apple.sh macosx
bash tools/package-mac-update.sh image "$out/FastCat.dmg"
```

完成正式签名、公证和票据装订后，再对最终 DMG 执行下列签名命令。在同一次发版中为 Intel 版本另设目录，`FCP_MAC_ARCH` 使用 `amd64`。

```bash
bash tools/package-mac-update.sh sign "$out/FastCat.dmg" < "$keys/update.seed"
```

签名脚本复核应用标识、版本、架构和 Sparkle 公钥，生成并验证 Sparkle 签名，再生成独立更新签名。客户端通过一次性回环地址将已验证的文件和版本交给 [Sparkle](https://sparkle-project.org/documentation/customization/)，无需托管额外的 XML。更新器仅接受目标版本和本次临时地址。

各平台都将成品及附带的 `.fcp.json` 放到同一公开下载目录，推荐按版本和架构分目录。签名绑定平台、架构、版本、构建、包格式、长度、摘要、系统和更新器最低版本，以及 Mac 归档签名。文件变更后需生成新构建并重新签名。

## 客户端行为与故障边界

- 启动、回到前台、打开更新通知、手动检查均可触发读取。直装版前台触发合并 5 分钟内的自动请求，应用运行时按约 30 分钟节奏检查。设备休眠时不保证定时。手动检查和安装前复核可立即执行。更新与线路版本刷新独立。
- 用户可选「下载并安装，重启应用」「仅下载」「稍后更新」。发布人可允许忽略本构建。日常更新默认稍后 24 小时再提醒，重要更新为 6 小时。后台下载和空闲安装由用户在本机开启，默认均关闭。空闲安装还要求发布人允许、应用离开前台至少 5 分钟、已登录且停留在首页、未连接且没有重连任务。系统安装包不走空闲安装。
- 下载期间保留现有连接，安装重启时可能短暂断开。安装前记录实际连接模式和用户的线路或分组选择。恢复记录和原会话一起保存，仅限原设备和原会话，15 分钟内有效，使用一次即消费。记录中没有密码、节点地址或旧的连接授权。
- 仅安装前确实已连接、发布策略和本机设置都允许时才恢复。新版或回退版本重新核对登录状态、设备、套餐、流量与可用线路，申请新的连接授权。临时网络故障在首次失败后按 2、5、10、20 秒重试。会话过期、权限不足、流量用尽、用户切换或主动断开均停止恢复。分组不可用时由用户决定重试或切换，不自动跳到其他分组。
- 已预配的虚拟网卡和系统代理按[桌面网络说明](desktop-network.md)工作。Mac 直装版恢复原本机代理或系统代理，商店版的系统隧道由系统管理。现有应用和代理设置冲突时保留用户修改。更新操作只重启应用，不会重启电脑。

| 安装方式 | 处理方式和边界 |
| --- | --- |
| Windows 独立 `FastCat.exe`、Linux AppImage | 在当前用户可写的位置创建独立工作目录。更新助手等待应用确认关闭，原子替换文件，启动新版本。启动失败或 90 秒内未收到健康信号时尝试恢复上一包。激活后 15 分钟内若连续 3 次短时间异常退出，下次启动尝试回退。回退的构建不再空闲自动重装。 |
| macOS 直装 DMG | Sparkle 负责校验、替换和重新打开。在可写的 `/Applications` 或 `~/Applications` 中另存经代码签名验证的备份。若替换后 60 秒没有健康信号且新应用已退出，尝试恢复原应用。受保护的目录需要系统授权，不承诺自助回退。 |
| 已安装 MSI、DEB、RPM | 交给系统安装器。MSI 适配受支持安装根目录下的 `FastCat/FastCat.exe`。Linux 要求 `pkcon`、相应包管理工具，以及名为 `fastcat` 且管理 `/usr/bin/fastcat` 或 `/opt/fastcat/FastCat` 的系统包。用户可能需要授权。系统安装成功后发生的应用崩溃需要管理员用系统包管理工具处理。 |
| 手动下载和商店渠道 | 未启用自动安装的版本保留下载与定位功能。商店版打开相应商店。用户自行替换应用或商店更新没有本次安装凭证，不能承诺自动恢复连接。 |

Windows 和 Linux 的便携版保留短期备份，启动时按 7 天清理过期工作目录。系统包在后续准备安装时清理。Mac 直装版按 7 天清理已识别的备份。断网、用户取消和 VPN 恢复失败不作为新程序崩溃处理。若环境不满足自动安装条件，用户可从官网获取已核验的适配版本。

## 灰度和消息

- 面板每分钟检查定时计划和发布健康。定时发布复核文件、签名、发布权限和当前平台版本。异常计划显示原因，管理员可以取消后重新安排。
- 新模板默认开启异常暂停，最小样本 20 台，可调整至至少 10 台。当前阶段的相应样本达到门槛后，安装失败率达到设定值（默认 5%）、回退率达到 2%、下载失败率达到 15% 或恢复失败率达到 10%，任一项触发暂停。样本不足时可以人工暂停。
- 自动安装可用时，日常和重要模板默认开启自动扩大灰度。启用后，从当前比例跳到下一个更高的 5%、20%、50%、100% 档位，分别需要至少 2、2、4、12 小时观察。每次扩大都要有本阶段足够多的成功安装，成功占比至少为 100% 减安装失败阈值，且未触发暂停。扩大前复核文件和签名，失败则暂停告警。没有足够样本时维持现有比例。
- `client.update` 默认走消息中心和符合条件的设备推送。普通提醒尊重稍后提醒和忽略设置。强制更新仍提示。`desktop.alert` 默认向管理员发送站内信和 Telegram，实际送达取决于通知规则、账号绑定及通道配置。
- 已登录设备通过 `/v1/account/release-report` 上报事件。同一设备、平台、构建、步骤只计一次，服务端只接收此前已向该设备提供的更新记录。上报失败时在原设备会话中暂存最多 16 项。匿名用户仍可检查更新，不纳入设备统计。完全无法启动且未回退、始终离线或已退出账号的设备可能缺少结果。健康数据代表已收到的回执。

## 隔离验收与正式上线

以下脚本在仓库根目录运行。使用临时密钥、测试账号和可丢弃的本地 `fcp_lab` 数据库。网页演练需要 Node.js 和 Chrome，Linux 演练需先准备上述 Docker 镜像，macOS 演练需要 Xcode 环境。

```bash
go run ./cmd/contracts -check
go vet ./...
export FCP_TEST_DB='postgres://postgres@127.0.0.1:5432/fcp_lab?sslmode=disable'
go test -timeout=20m -p 3 -count=1 ./...
bash tools/test-web.sh
FCP_TEST_APPIMAGE=1 bash tools/test-desktops.sh
bash tools/test-update-tun.sh
bash tools/test-mac-update.sh
```

| 验收范围 | 本地结果 |
| --- | --- |
| 面板与 SDK | 版本发布页面、验签失败、撤回、定时取消、告警去重、灰度复核和跨设备保护通过。 |
| Windows、Linux | x64、ARM64 交叉构建与静态检查通过。Linux ARM64 在无外网容器中用两份真实 AppImage 和 GTK 虚拟显示器演练正常安装及首次启动故障回退。两次均恢复了登录态和 QUIC 代理，并核对了数据库回执。AppImage 使用解包运行模式。 |
| Linux TUN | 单独在只有回环网络的容器内验证 SDK 升级、回退、虚拟网卡重新创建、双栈 DNS 和路由还原。此测试需要 Docker 支持 `/dev/net/tun` 及容器内 `NET_ADMIN`。 |
| Mac | 直装与商店目标分别构建。用临时密钥和临时签名的测试应用完成 DMG 制作、Sparkle 签名验证与独立更新签名，未替换本机已安装程序。 |

正式放量前仍需验证 Windows Authenticode 正式包和 MSI 的授权与重启、真实 Linux 发行版的 AppImage 挂载及 DEB/RPM 安装、真实 macOS 12 与当前系统上 Developer ID 签名并公证的两版应用间更新、权限拒绝、断电恢复及真实 VPN 网络切换。生产 Telegram、系统推送和下载分发也需在获准的发布环境联调。
