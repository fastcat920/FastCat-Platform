# FastCat Platform

[五阶段重设计与本地验收](docs/redesign.md) · [预编译一键安装、分域部署与回退](deploy/control/README.md) · [旧账号权限核对](docs/phase-6.md#离线数据格式)

单一仓库包含原生应用、官网、管理后台、客服、线路和计费服务。当前交付范围是本地隔离环境。生产发布前仍需完成[实机和真实环境清单](docs/phase-6.md#正式上线前必验)。

| 要做的事 | 入口 |
| --- | --- |
| 用用户编号查单、核对节点下发、跟踪提现和云端任务 | [后台跨菜单操作与本地验收](docs/admin-workflows.md) |
| 发放优惠券、配置邀请、生成礼品卡、创建活动与核对价格 | [营销操作指南](docs/marketing.md) · [分阶段验收](docs/marketing-acceptance.md) |
| 管理云账号、服务器、解析、证书及 OSS 配置 | [云资源使用与部署](docs/cloud-resources.md) |
| 配置通知规则、Telegram、邮件、六端推送和发送记录 | [消息通知与设备接入](docs/notifications.md) |
| 设置智能体、知识检索与回复草稿 | [客服智能体和知识库](docs/support-ai.md) |
| 准备六端共用的 OSS 文件 | [配置生成、签名、镜像检查和客户端构建](docs/native.md) · [六端字段示例](deploy/oss/document.example.json) |
| 构建候选包、分批发布和校验升级 | [分发与升级](docs/distribution.md) |
| 部署本地控制台、API、任务进程和数据库 | [控制平面部署](deploy/control/README.md) |
| 服务器与分组、批量创建线路、主备切换、分流策略和运维 | [服务器管理与线路发布](docs/server-management.md) · [部署命令](deploy/README.md) |
| 核对退款与渠道对账、批量发券、在线客服及云报价 | [业务操作](docs/business-operations.md) |
| 查看早期六阶段的交付范围与本地复验 | [本地结果与上线条件](docs/delivery.md) · [核验摘要](docs/acceptance-native.json) |
| 查看分阶段结果或运行全量检查 | [验收清单](docs/gates.md) · [迁移演练与整体验收](docs/phase-6.md) |
| 查看设计边界、目录和接口 | [架构说明](docs/architecture.md) · [界面原则](design/clients.md) |

## 原生应用

Android 使用 Kotlin。Apple 三端使用 SwiftUI。Windows 与 Linux 分别使用 Win32 和 GTK 4。六端共享编译进应用的 Go 核心。各端只内置同一份公开引导文件，运行时读取同一个签名对象 `fastcat.json`。连接线路由业务 API 按设备身份授权。用户凭据、个人信息、私有线路和签名私钥均不得写入公共 OSS。

## 本地开发

需要 Go 1.26 及 C 编译器。运行 `bash tools/check.sh` 完成依赖、格式、静态、竞态和构建检查。运行 `go run ./cmd/server` 后可访问本机 `GET /v1/health`。

完整复验按[第六阶段](docs/phase-6.md)准备隔离数据库和测试环境后执行 `bash tools/phase6.sh`。该命令不自动操作手机。运行 `bash tools/test-native-matrix.sh` 单独检查各原生目标及其引导文件。

## 第一阶段实验

仅在自有测试设备及隔离局域网内使用。新建 build 目录后运行下列命令，LAN_IP 使用本机私网地址。端点文件必须是新文件，不要分发测试包。

```sh
mkdir -p build
go run ./cmd/lab -listen "$LAN_IP:0" -out build/peer.cfg
```

另启终端。Android 需要 JDK 17、SDK 35、NDK 28.2、Gradle 8.11.1。可用 GRADLE 指定 Gradle 可执行文件。Apple 需要 Xcode、XcodeGen 和 Apple Silicon。

```sh
bash tools/mobile.sh android
bash tools/lab-android.sh build/peer.cfg
bash tools/mobile.sh apple
bash tools/lab-apple.sh build/peer.cfg
```

iOS 模拟器在 Xcode 中运行 FastCatLab。真机需设置 FCP_DEV_TEAM 作为开发签名团队，在设备上确认临时配置。先断开已有 VPN。模拟器仅在宿主进程运行同一扩展消息处理函数，不认为系统 VPN 已启动。

实验票据与证书默认 45 分钟过期。私钥只在端点内生成。更换测试端后重新生成测试包。临时证书、配置、描述文件、设备列表、签名产物均不得提交。

后续交付按[分阶段复验记录](docs/delivery.md)推进。
