# 六端原生应用与一份公开配置

六个客户端都读取同一个 HTTPS 对象 `fastcat.json`。每个包里内置相同的 `bootstrap.json`，只含环境标识、公钥、最低配置修订号和一至六个镜像 URL。更改 API 地址及官网时更新这个对象。客户端版本、更新消息和下载地址由面板直接提供，见[发布操作](distribution.md)和[桌面更新与恢复](desktop-update.md)。新增未预置镜像或轮换内置公钥需要先分发新客户端。个人资料、线路、套餐权益和短时连接授权由签名业务 API 提供，不能放进此公开文件。

管理员在「内容与发布 → 客户端基础配置 → 设置客户端功能」管理在线客服、商店入口和节点延迟显示。在「营销推广 → 邀请返佣 → 客户端邀请入口」管理邀请入口。注册沿用用户管理中的注册设置。商店、邀请控制主导航可见性，不撤销订单和返佣权益。新表初始开启客服、商店和邀请，延迟沿用签名配置。新版客户端通过已有的 `/v1/public/features` 请求同步，未提供 `client_features` 时使用签名配置和默认导航。旧客户端需先升级。基础配置仍须保持签名有效。

| 平台 | 窗口和交互 | 设备与会话 | 网络入口 |
| --- | --- | --- | --- |
| Android 8+ | Kotlin 与原生 Android Views、Camera2 | Android Keystore 签名，AES-GCM 与原子文件 | VpnService |
| iOS 15+、tvOS 17+ | SwiftUI | Keychain，宿主和各自扩展共享 | NetworkExtension Packet Tunnel |
| macOS 12+ | SwiftUI、AppKit | Keychain | 直装版使用本机 HTTP CONNECT，商店版使用 Packet Tunnel 扩展 |
| Windows | Win32，原生窗口、控件及消息循环 | 用户级 DPAPI | 本机 CONNECT、系统代理或已预配网卡的指定网段 |
| Linux | GTK 4 原生控件 | Secret Service 与 secret-tool，缺失时拒绝明文降级 | 本机 CONNECT、GNOME 代理或已授权的指定网段 |

用户界面各自原生，Go 的 `sdk/terminal` 和 `sdk/remote` 编译进入每一端。Apple 通过静态库，Android 通过 AAR，Windows 和 Linux 直接链接。桌面支持 HTTP 代理，Mac 商店版接入系统扩展，Linux、Windows 提供按网段接入的选项，详见[桌面隧道与验证范围](desktop-network.md)。独立 iOS 坐席应用复用签名配置，并采用单独的身份和权限。管理后台与官网继续使用浏览器。旧界面与过渡桥接程序可在提交 `55e6da0` 回查。

## 线路刷新与入口恢复

六端登录后从业务 API 获取当前设备有权使用的线路。回到前台或重新激活桌面窗口时立即检查，前台停留时约每 30 秒检查一次。Apple 宿主优先复用账户概览中的最新线路版本。系统 VPN 进程独立检查，收到宿主变更提示后自行鉴权。Android 和 Apple 的系统隧道即使界面在后台也会在健康检查时更新线路。

- `GET /v1/client/network` 使用设备签名和会话认证。客户端在条件请求中发送上次的 ETag，版本相同返回 304。线路发布版本、可用入口、套餐可见范围、分组或信任信息变化会改变对应设备的版本。公开 OSS 配置有独立的修订号。
- 节点列表缓存包含展示名称、节点 ID、计费倍率、分组展示信息和版本，不含入口地址、证书或探测目标。临时请求失败保留原列表。退出登录或授权失效清空缓存。账号权限、流量和设备状态仍由服务端在申请授权和落地验证时检查。
- 连接期间，QUIC 用保活包检测无业务流量时的静默断路，客户端空闲超时设为 15 秒。这个值不等于恢复时限。手选线路只尝试该线路允许的入口，手选分组只在该组内恢复。固定首选仅有一个入口。
- 已失效的入口排在同线路备用入口之后，重新连接需要新的授权。首次恢复失败后按 1、2、4、8 秒退避，后续间隔最多 8 秒，自动重试窗口为 60 秒。主动断开、授权明确被拒、信任根无效或公开配置过期时停止。系统健康检查会结束已超出恢复窗口的隧道。
- 原入口仍可用时保留已有传输。断路时不重放已经写入的应用数据，浏览器下载、长连接等可能需要业务端重新建立。

### 选择分组或单个节点

首页区分选路方式和实际连接节点。在「线路选择」中展开分组即可查看单个节点、倍率和延迟。分组里的节点顺序由面板发布，点分组标题只展开或收起列表。没有可见分组的节点直接列出，有其他分组时放在「其他节点」。

| 选择 | 连接与故障恢复范围 |
| --- | --- |
| 全局优选 | 从账号可用且允许自动优选的节点中选择 |
| 组内优选 | 只尝试本组允许自动优选的可用节点。全组不可用时可重试或手动改选全局优选 |
| 点单个节点 | 固定使用该节点，故障时可切换该节点的备用入口 |

「仅手动选择」组的主节点可直接点选，不参加全局或任何组内优选。如果全部节点都需要手动选择，客户端会提示指定节点。切换选路范围时，已连接的客户端会尝试重新连接。修改分组名称或排序不会主动中断仍符合条件的连接。

分组通过面板业务 API 同步，无需修改公开配置。后台维护步骤见[服务器和节点分组](server-management.md#整理并发布客户端节点)。

### 列表内的节点延迟

打开「线路选择」后，每个固定节点的右侧会显示本机到节点完成 QUIC 握手的耗时，包含入口选择和必要的域名解析。同一节点的多个入口沿用连接时的优先级和备用策略，列表只显示一个结果。组标题展示本机测得的可用延迟，具体连接结果以实际握手为准。公开配置 `features.latency` 取 `number` 时显示毫秒，取 `icon` 时用闪电表示握手成功。失败时显示超时、无法连接或检测失败。

打开列表时，客户端最多同时检测 6 个节点。单个节点的握手时限为 5 秒，每轮检测含获取线路列表最多 20 秒。已完成的结果按节点 ID 逐条显示，列表顺序不变。超时的节点显示「超时」，未能开始检测的节点显示「检测失败」。检测期间仍可选择线路。

同一线路版本的结果在进程内保留 30 秒，点「重新检测」可跳过缓存。关闭列表或切换节点时会取消未完成的检测。检测只校验节点握手，不申请业务授权、不访问第三方网站，也不会切换当前连接。套餐授权、剩余流量及目标网站的可用性需单独确认。

## Apple 系统兼容性

iOS 15 使用单栏导航、原生列表下拉刷新、系统相册选择器和 AVFoundation 扫码。macOS 12 使用原生窗口组和侧边栏。新版系统继续使用可用的原生导航、相册和扫码控件。三个平台的公开配置、会话和连接协议保持一致。

运行 `bash tools/test-native-matrix.sh` 后，在生成的 `summary.json` 中检查 `minimum_os` 和 `extension_minimum_os`。构建检查会同时核对各包的 Info.plist、Mach-O 可执行文件及 Go 静态库的最低版本。iOS 客服端以及独立的 iOS 测试应用和测试扩展也以 15.0 为最低版本。

正式发布前，分别在 iOS 15、macOS 12 和 tvOS 17 上安装并启动。iOS 和 Apple TV 需验证系统 VPN 授权、连通与断开，iOS 还需验证真机扫码、相册和客服会话。Mac 需覆盖 Intel 和 Apple Silicon 的系统代理设置与恢复。新版模拟器上的兼容分支测试单独记录。

## iOS 用户端按钮

在 SwiftUI 的 `Button` 上使用 `.fcAction`。配色表达操作含义，尺寸由按钮所在位置决定。表单导航行、系统确认框和首页连接按钮保留各自的交互方式。

| 场景 | 默认可见高度 | 用法 |
| --- | --- | --- |
| 购买、续费、提交订单 | 48 pt | `.fcAction(.primary)` |
| 同行的次要操作，如开启新周期 | 48 pt | `.fcAction(.secondary)` |
| 发送验证码、兑换 | 40 pt | `.fcAction(.secondary, size: .medium)` |
| 复制、重试、编辑 | 32 pt | `.fcAction(.neutral, size: .small)` |
| 消息、客服、刷新、关闭 | 44 pt | `.buttonStyle(FCIconButton())`，提供可读的操作名称 |
| 模式切换 | 40 pt | `FCSegmentedPicker` |

- 默认字号下使用表中高度。触控范围至少 44 × 44 pt。大字号或长文案可换行增高。
- 卡片内边距 16 pt。并排操作用 `FCButtonGroup`，等宽、间隔 12 pt。空间不足时减少列数，超大字号和 iOS 15 使用单列。图标与文字间隔 8 pt。
- 需要确认的移除和取消订单操作保留 `role: .destructive` 和原有确认流程。异步操作传入 `loading:`，加载期间保持尺寸并禁止重复点击。
- 模拟器回归工程只引用客户端按钮和语言文件。它使用独立应用标识，点击不会产生订单或调用 VPN 服务。将 `FCP_IOS_SIM` 设为 iOS 17 或更新版本的 iPhone 模拟器 UDID 后，在仓库根目录运行以下命令。

```sh
xcodegen generate --spec labs/apple/Buttons/project.yml
xcodebuild -project labs/apple/Buttons/FastCatButtonChecks.xcodeproj \
  -scheme ButtonChecks -destination "platform=iOS Simulator,id=${FCP_IOS_SIM}" \
  -derivedDataPath "$PWD/build/Apple-button-checks" -parallel-testing-enabled NO test
```

## 生成和发布

在隔离签名环境操作，私钥文件留在那里。初次运行需要一个不存在的新目录。下面的域名是占位示例。

```sh
mkdir -p build .local
go build -o build/fcp-config ./cmd/fcp-config
build/fcp-config init .local/oss fastcat-demo https://files.example.invalid/fastcat.json
# 编辑 .local/oss/document.json 的实际 API、官网、条款、隐私地址和开关
build/fcp-config sign .local/oss/bootstrap.json .local/oss/document.json < .local/oss/seed.b64 > build/fastcat.json
build/fcp-config verify .local/oss/bootstrap.json build/fastcat.json
# 下一次用上一次已签名对象生成草稿，再编辑、签名、验签
build/fcp-config next .local/oss/bootstrap.json build/fastcat.json > .local/oss/next.json
```

只上传已验签的 `fastcat.json`，不要上传目录、测试凭证、私钥或未签名草稿。在镜像以原子替换方式发布相同字节。建议设置 `Cache-Control: no-cache`，每个镜像发布后取回文件重新验签并比对摘要。签名机和线上服务分离。紧急撤销配置时，将正确内容作为更高修订号发布。过期的已签名配置可作为 `next` 的基准，客户端不会将其用作离线策略。

发布后，在分发机上运行下面的只读检查。仅需公开文件。它复用客户端加载器，按 `urls` 中的顺序报告镜像序号、状态及修订号。任何镜像离线、签名错误、版本落后或超前、同修订冲突、字节不同都会返回非零退出码。检查工具只发起读取请求，未修改 OSS 对象或重新签名。

```sh
build/fcp-config check-mirrors bootstrap.json fastcat.json
```

完整 [六端字段示例](../deploy/oss/document.example.json) 仅用于对照结构，含占位哈希、演示 URL 与固定时间，不可直接发布。初始草稿使用当前时间、7 天有效期、空的版本列表、关闭注册和客服。时间单位为 Unix 秒。`api` 只接受 HTTPS 源地址，不能附带路径和结尾斜杠。

| 字段 | 规则 |
| --- | --- |
| `revision` | 同一部署单调递增，独立于应用版本。同号不同内容冲突会被拒绝 |
| `issued`、`expires` | 最长 30 天，签发时间最多允许提前 120 秒。须在到期前发布新修订 |
| `features` | `registration` 与 `support` 开关，`latency` 为 `number` 或 `icon`。新版优先读取面板业务配置，注册仍以服务器授权为准 |
| `releases` | 每个平台至多一条，`version` 用三段数字展示，`build` 为该端持续递增的整数。同版本更高构建号会触发更新 |
| `rollout_bps` | 0 暂停，100 为 1%，10000 全量。按部署、平台和设备公钥摘要稳定分组 |
| `required_below` | 小于该构建号时要求升级。仅允许全量发布时配置，不能超过新构建号 |
| `artifacts` | 优先精确架构，缺失时选 `universal`。iOS、tvOS 和 macos-store 允许 App Store 或 TestFlight。其他平台填写实际文件长度和小写 SHA-256。直装客户端下载并复核，Android 请求系统安装，面板自动安装版本使用[桌面更新器](desktop-update.md)，其余流程见[候选包与发布](distribution.md) |

签名覆盖固定域标识和结构化文档。拒绝未知字段、重复键、错误大小写、错误环境、无效签名和超过 256 KiB 的文档。读取 OSS 不携带会话、设备标识或 Cookie，不跟随重定向。使用 5 秒总时限并发读取镜像，优先可验证的最高修订。启动先校验本地缓存，无可用缓存时在线读取。进入前台及使用期间由宿主轮询触发，到 5 分钟或临近过期时重新获取。手动检查会立即联网。刷新失败且旧配置仍有效时继续使用。退出登录保留独立签名缓存。过期且无法联网时保留断开与退出能力，拒绝依赖旧配置的新请求。清除应用数据会失去本地修订记录，内置最低修订号仍然生效。

## 构建与复验

应用默认版本 `0.1.0`、构建号 `1`。设置 `FCP_VERSION`、`FCP_BUILD` 和 `FCP_OSS_BOOTSTRAP`（仅公开引导文件的绝对路径）。相同构建号可供不同平台使用，单个平台发布时必须递增。正式包不能使用测试端点或临时根证书。

```sh
export FCP_OSS_BOOTSTRAP="$PWD/.local/oss/bootstrap.json"
export FCP_VERSION=0.1.1 FCP_BUILD=2
FCP_MODE=Release bash tools/android.sh
bash tools/apple.sh iphonesimulator
bash tools/apple.sh appletvsimulator
bash tools/apple.sh macosx
bash tools/desktop.sh windows amd64
bash tools/desktop.sh windows arm64
bash tools/desktop.sh linux amd64
bash tools/desktop.sh linux arm64
```

- Android 需要 JDK 17、SDK 35、NDK 28.2、Gradle 8.11.1。Release 产出未签名 APK，需独立使用发行签名。设置 `FCP_ARCHS` 可指定 gomobile 目标。
- 构建 Mac 静态库使用 Go 1.26.x。[Go 1.26 的 macOS 支持说明](https://go.dev/doc/go1.26#darwin)列出了后续工具链对系统最低版本的要求。
- Apple 需要 Xcode、XcodeGen 及 Apple Silicon。`FCP_DESK=1` 选择 iOS 坐席应用。`FCP_MAC_ARCH=amd64` 生成 Intel 目标。设备构建使用 `iphoneos`、`appletvos`，正式包需 `FCP_DEV_TEAM`、证书与相应权限。
- 桌面产出在 `build/native/<os>-<arch>`。Linux 需要 GTK 4、Secret Service、secret-tool，默认通过桌面环境打开浏览器。Windows 使用用户会话凭据存储。桌面发布前还需封装并签名安装程序。
- 仅供隔离调试时，按 [第四阶段](phase-4.md) 启动体验服务并使用 `FCP_LAB_DIR`。Android 运行 `bash tools/android.sh` 与 `bash tools/test-native-android.sh fresh`。Mac 运行开发签名构建和 `bash tools/test-native-mac.sh fresh`。Apple 模拟器运行 `bash tools/test-apple.sh <sdk> fresh`。每轮提高 `FCP_BUILD`，重建并用 `resume` 验证。测试服务退出后测试安装包将失去服务，需用新的测试环境重新构建。
- `docker build -t fcp-gtk-lab:17 -f deploy/Dockerfile.gtk-lab deploy` 准备测试镜像。使用 `FCP_TEST_DB` 运行 `bash tools/phase4.sh`，包括 GTK 4 临时显示器和 Windows/Linux 交叉构建。Linux 容器只用受控入口和临时密钥存储，未启用用户系统代理。

## 2026-12-17 本地验收

| 场景 | 证据 |
| --- | --- |
| 一份文件六端读取 | `TestOneDocumentAllHosts` 同一 HTTPS 文件六个目标，含签名切换、缓存与登录隔离。`TestSingleFileSixPlatforms` 验证更新和架构选择 |
| 同批实际进程 | Android TFY-AN00 构建 14 → 15，Mac、iOS 与 tvOS 模拟环境构建 8 → 9 使用同一份文件。四份运行报告文档摘要均为 `4d89a6aee01842b44dd1e46b567116ca9b87f7211fde92a265bca526d4fdea56`，升级后同一设备、一笔订单、测线及加密回环通过 |
| 原生桌面 | Linux ARM64 GTK 4 隔离容器内从 1 升至 2，实际窗口与控件。Windows、Linux 的 x64 与 ARM64 交叉构建与静态检查。`TestProxyAndUsage` 核对断开后的端口和 3,072 字节流量。Intel Mac 已编译 |
| 打包 | Android Release 解包确认引导文件只含 `oss`，无旧框架，包含 arm64-v8a、armeabi-v7a、x86_64。iOS 与 tvOS 真机目标及扩展编译通过 |

保留 [各平台实机与发行要求](phase-4.md)。真实 VPN 授权、实际系统路由、桌面密钥环和系统代理恢复、Windows GUI、苹果设备与分发、跨公网及高负荷流量均需相应环境。Linux 测试容器 UDP 接收缓冲区调高受限，回环成功不能用来估算吞吐。

### 发布后跨端刷新

用 `cmd/experience` 的同一环境构建四端调试程序后，设置 `FCP_LAB_DIR`、`FCP_IOS_SIM`、`FCP_TV_SIM`、`FCP_BUILD`，在专用调试设备上运行 `bash tools/test-config-change.sh`。脚本只安装一次，先测修订 1，再由 Chrome 以演练管理员身份提交修订 2。重新打开原安装包，在手动刷新前断言延迟显示从 `number` 切换到 `icon`，再复查手动刷新、订单、会话、设备、诊断和加密回环。开启 `FCP_RUN_DESKTOP=1` 后，同一个脚本还会在 GTK 测试镜像中运行 Linux 应用，在构建机上运行 Windows 的桌面控制逻辑。Windows 的系统窗口和 DPAPI 需要在 Windows 上另测。

此前构建 17 使用手动刷新。Android 真机、Mac、iPhone 和 Apple TV 模拟器四份报告，修订 1 的摘要均为 `5f35972305c4c6bd4b6be335d549993c565feb68c84fcdb60df7b0f93d45a700`，修订 2 均为 `7ae18681a5ea87879b3daa27da49c71c28b99f4c3913729a35dac408c4181d7c`。切换后每端仍为原测试账号下一笔已付订单、一台设备。测试用签名每次随机，重跑摘要会变化。

## 2026-12-18 统一配置与系统隧道复验

| 检查 | 验证方式 | 结果 |
| --- | --- | --- |
| 包内公开引导文件 | 在 Apple Silicon 构建机设置 `FCP_OSS_BOOTSTRAP`、`FCP_BUILD`、`FCP_VERSION` 并运行 `bash tools/test-native-matrix.sh` | Android 三种 ABI、iOS、tvOS、两个扩展、Mac 两种架构、Windows 与 Linux 两种架构以及 iOS 坐席均编译通过。同一批引导文件摘要见 `build/matrix-*/summary.json`。Apple 设备目标为无签名编译检查 |
| 一次发布，六个目标 | 构建 26 使用 `FCP_RUN_DESKTOP=1` 和 `tools/test-config-change.sh`。同一轮先注册、下单、连接，再通过浏览器上传修订 2，重开原包 | 六个目标的修订 1 文档摘要都为 `ffba1da3f7ac91291184e43cedc429a2d3ed141bd5f1550eceb13d2138b141f7`，修订 2 都为 `91655f865d46d77d2e6ddde2829f4ee84fb37c996a79fa4952ef42f7f2eb79b2`。镜像为本地 HTTPS 服务 |
| 应用与扩展同时工作 | `TestTunnelSharesVerifiedCache`、iOS 和 tvOS 模拟器的 `shared-cache` 检查 | 主应用和隧道分别写自己的公开缓存，第二个读取者复用同一钥匙串中的登录凭据。只接受同一部署中验签通过的较新修订。扩展不写登录会话。坐席在前台单独刷新 |
| 运行中更换业务域名 | `TestActiveAPIChange` 使用两个本地 TLS 端点 | 新授权只向新接口申请一次，原有 QUIC 数据流保持可用。仅改变显示开关不重复申请授权。配置过期后禁止建立新数据流 |
| Android 的后台更新 | 连接后返回桌面，再发布第二个修订，界面保持在后台 | 本轮 298 秒后观察到加密缓存长度变化。再次检验 IPv4、IPv6 流量，断开后重开同一版本，从签名内容中核对修订和摘要。298 秒是这次的观测值，系统调度会影响实际时间 |

**Android 系统测试步骤**

1. 创建名称为 `FCPLocal35` 的独立 API 35 安卓模拟器。用 `ANDROID_SERIAL` 指定该模拟器。先设置 `FCP_TEST_DB`、`FCP_BUILD` 和 `FCP_LAB_DIR`，指向隔离数据库、测试构建号和新的空闲目录。在本机执行 `go run -tags web ./cmd/experience -android-emulator -out "$FCP_LAB_DIR"` 启动专用演练服务。它仅监听本机回环地址，通过模拟器的 `10.0.2.2` 提供 API 和 QUIC。其他平台测试请另起普通演练实例。准备好 Android 构建工具链。此轮先保持模拟器无 VPN。
2. 执行 `FCP_BG_CHECK=1 bash tools/test-android-vpn.sh`。脚本仅接受上述专用模拟器。它安装独立的测试应用与探针，操作界面通过系统授权，只为 `100.69.0.2`、`198.18.0.1`、`fd52:fc:1::1` 添加单地址路由。独立应用向测试 DNS 查询 `probe.fastcat.invalid`，分别对两个返回地址进行 TCP、UDP 回环。落地仅连接本轮回环服务。
3. 断开后独立探针确认没有活动 VPN。测试中还将连接状态下的探针重启了 16 次，均通过。模拟器网络切换时需等系统报告新网络解除阻止才发送首包。任何一次 DNS 或收发失败都会使本轮失败。
4. 真机上的系统授权、默认路由、其他应用流量、后台与切网仍需上线前单独验收。模拟器只校验指定测试路由。真实设备的健康检查没有开启系统级全局代理。

### 冷启动和后台更新

本轮编译与测试对应本地提交 `7fcc945`，使用隔离服务。下表中的数字为本地测试构建号，不是对外发行的版本。

| 构建 | 检查内容 |
| --- | --- |
| 28 | Android Release 和 Apple 无签名 Release 编译，检查包内引导文件、版本、架构、扩展和调试入口。Windows 和 Linux 分别检查 x64、ARM64 可执行文件 |
| 29 | 同一测试发布员通过浏览器发布修订 2。六个目标重开后，在任何手动检查前已看到 `icon`。两次修订各自的文档摘要在六端一致。应用未重装，原账号仍有一台设备和一笔已付订单 |
| 30 | Android 模拟器保持 VPN 连接并退至后台，发布 293 秒后观察到缓存更新。更新前后独立应用均完成 DNS A、AAAA、TCP 和 UDP 双栈验证。断开后验证系统状态，重开读取新签名内容 |
| 31 | iOS 用户应用和坐席应用在模拟器独立运行。完成提问、接单、临时授权、查看、协助和结束会话 |
| 32 | 从本地提交导出纯源码，使用已缓存的第三方依赖离线重新构建。生成全新的隔离签名和引导文件，验证两次签名与修订递增，重新检查 10 个构建目标、两个扩展及后台服务。详情见[本地验收摘要](acceptance-local.json) |

`TestColdStartRotation` 使用两个本地 HTTPS 服务模拟业务地址变更，旧服务会返回 401。六端和 iOS 坐席均可先渲染已验签缓存，随后第一个业务请求使用更新后的地址，旧地址收到零次请求，登录态保留。只有缓存仍有效时才允许在镜像短暂不可用期间沿用旧配置。自动检查失败后 15 秒内合并重试，手动检查和配置到期可直接重试。`TestNearExpiryRefresh` 另测最后一分钟的刷新频率。

构建检查中，`tools/apple.sh <sdk> --check-release` 将无签名产物写到独立的 `build/check-Apple-<sdk>`。默认 Release 仍检查签名。测试包、未签名编译结果和示例公钥不可作为分发包发布。
