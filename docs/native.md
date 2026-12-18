# 六端原生应用与一份公开配置

六个客户端都读取同一个 HTTPS 对象 `fastcat.json`。每个包里内置相同的 `bootstrap.json`，只含环境标识、公钥、最低配置修订号和一至六个镜像 URL。更改 API 地址、官网、功能开关及发布信息只需更新这个对象。新增未预置镜像或轮换内置公钥需要先分发新客户端。个人资料、线路、套餐权益和短时连接授权由签名业务 API 提供，不能放进此公开文件。

| 平台 | 窗口和交互 | 设备与会话 | 网络入口 |
| --- | --- | --- | --- |
| Android 8+ | Kotlin 与原生 Android Views、Camera2 | Android Keystore 签名，AES-GCM 与原子文件 | VpnService |
| iOS 15+、tvOS 17+ | SwiftUI | Keychain，宿主和各自扩展共享 | NetworkExtension Packet Tunnel |
| macOS 12+ | SwiftUI、AppKit | Keychain | 直装版使用本机 HTTP CONNECT，商店版使用 Packet Tunnel 扩展 |
| Windows | Win32，原生窗口、控件及消息循环 | 用户级 DPAPI | 本机 CONNECT、系统代理或已预配网卡的指定网段 |
| Linux | GTK 4 原生控件 | Secret Service 与 secret-tool，缺失时拒绝明文降级 | 本机 CONNECT、GNOME 代理或已授权的指定网段 |

用户界面各自原生，Go 的 `sdk/terminal` 和 `sdk/remote` 编译进入每一端。Apple 通过静态库，Android 通过 AAR，Windows 和 Linux 直接链接。桌面支持 HTTP 代理，Mac 商店版接入系统扩展，Linux、Windows 提供按网段接入的选项，详见[桌面隧道与验证范围](desktop-network.md)。独立 iOS 坐席应用复用签名配置，并采用单独的身份和权限。管理后台与官网继续使用浏览器。旧界面与过渡桥接程序可在提交 `55e6da0` 回查。

## Apple 系统兼容性

iOS 15 使用单栏导航、原生列表下拉刷新、系统相册选择器和 AVFoundation 扫码。macOS 12 使用原生窗口组和侧边栏。新版系统继续使用可用的原生导航、相册和扫码控件。三个平台的公开配置、会话和连接协议保持一致。

运行 `bash tools/test-native-matrix.sh` 后，在生成的 `summary.json` 中检查 `minimum_os` 和 `extension_minimum_os`。构建检查会同时核对各包的 Info.plist、Mach-O 可执行文件及 Go 静态库的最低版本。iOS 客服端以及独立的 iOS 测试应用和测试扩展也以 15.0 为最低版本。

正式发布前，分别在 iOS 15、macOS 12 和 tvOS 17 上安装并启动。iOS 和 Apple TV 需验证系统 VPN 授权、连通与断开，iOS 还需验证真机扫码、相册和客服会话。Mac 需覆盖 Intel 和 Apple Silicon 的系统代理设置与恢复。新版模拟器上的兼容分支测试单独记录。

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
| `features` | `registration` 与 `support` 开关，`latency` 为 `number` 或 `icon`。注册仍以服务器授权为准 |
| `releases` | 每个平台至多一条，`version` 用三段数字展示，`build` 为该端持续递增的整数。同版本更高构建号会触发更新 |
| `rollout_bps` | 0 暂停，100 为 1%，10000 全量。按部署、平台和设备公钥摘要稳定分组 |
| `required_below` | 小于该构建号时要求升级。仅允许全量发布时配置，不能超过新构建号 |
| `artifacts` | 优先精确架构，缺失时选 `universal`。iOS、tvOS 和 macos-store 允许 App Store 或 TestFlight。其他平台填写实际文件长度和小写 SHA-256。直装客户端下载并复核，Android 请求系统安装，桌面定位成品，见[候选包与发布](distribution.md) |

签名覆盖固定域标识和结构化文档。拒绝未知字段、重复键、错误大小写、错误环境、无效签名和超过 256 KiB 的文档。读取 OSS 不携带会话、设备标识或 Cookie，不跟随重定向。使用 5 秒总时限并发读取镜像，优先可验证的最高修订。启动先校验本地缓存，无可用缓存时在线读取。进入前台及使用期间由宿主轮询触发，到 5 分钟或临近过期时重新获取。手动检查会立即联网。刷新失败且旧配置仍有效时继续使用。退出登录保留独立签名缓存。过期且无法联网时保留断开与退出能力，拒绝依赖旧配置的新请求。清除应用数据会失去本地修订记录，内置最低修订号仍然生效。
