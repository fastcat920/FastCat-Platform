# Agent 与客户端内核第二轮优化验收

本轮以降低重复工作和内存分配为目标。沿用现有 QUIC 窗口、UDP 包上限、授权刷新与故障恢复策略，保留原生客户端和现有计费格式。所有操作限于本地与临时测试库。

## 分阶段验证

| 阶段 | 改动与约束 | 本轮检查 |
| --- | --- | --- |
| 1 | 建立模拟对端的 TCP、UDP 往返基准，检查数据内容并记录分配、吞吐和延迟分位数 | 保存优化前的测试二进制，交替对比同一机器上的两版 |
| 2 | 相同新鲜授权快照可供等待中的并发注册复用。仅活动服务按 Agent ID 和部署版本条件拉取。保留定期授权同步、探活和状态上报 | 32 个注册请求均在同一快照中，模拟每次等待 20 ms，获取快照从 32 次降至 1 次。覆盖旧面板、配置变化、冷启动、错误版本、撤销 |
| 3 | 中继和落地复用分方向的复制缓冲，保留普通 UDP 接收容量，超出小帧缓冲时按需分配 | 校验 65507 字节大包。模拟 1200 字节 Shadowsocks UDP 封装读取，稳定复用时从 65600 B、7 次分配降至 0 B、0 次。不含加密及网络 IO |
| 4 | UDP 每个流共用一个 60 秒空闲计时器。包视图按实际起始位置直接复制 | 双向活跃、阻塞写、提前关闭、分段包、短缓冲及竞态检查通过 |
| 5 | Apple 复用空读缓冲及最多 8 个包的交付数组，已交付数据独立持有。Android 同一会话合并重叠成功的健康检查，保留后台心跳 | Android arm64 新建 AAR 并构建调试 APK，Apple 缓冲检查和三个目标的 Swift 类型检查通过 |
| 6 | 规则数至少 64 且至少 32 条可索引时使用索引，保持原优先级。简化 DNS 解析。同一轮探测仅合并地址、证书名、候选顺序、并发策略均相同的线路 | 840 种组合与线性结果一致。重复 DNS 查询分配约 1092 → 356 B。验证分组边界、入口选择、取消和结果归属 |
| 7 | 采样仅读取必要字段，汇总连续同类重试日志。每页最多 256 条目录记录，每批最多 64 份回执，确认后才移除 | 模拟 1000 条 TCP 连接的采样分配从 146913 → 17600 B，1028 → 23 次。回执丢失、并发追加和重启场景下 1032 份计量去重后一致，保留损坏和未完成文件 |
| 8 | 隔离联调、跨平台构建、性能复测和长时间运行 | 综合回归和构建结果见下文。24 小时长测单独记录，尚未纳入通过项 |

## 本机前后对比

Apple M2，darwin/arm64，Go 1.26.2，GOMAXPROCS=4。两版各跑 8 轮，每轮每项 1.5 秒，交替执行。表中为各轮的中位数。每次只有一次往返在途，吞吐为双向应用有效载荷，延迟分位数使用每轮最后至多 4096 个样本。

| 指标 | TCP 16 KiB 优化前 → 后 | UDP 1200 B 优化前 → 后 |
| --- | --- | --- |
| 双向吞吐 MB/s | 296.63 → 363.17 | 157.76 → 191.59 |
| P95 往返 µs | 163.79 → 121.63 | 24.85 → 16.62 |
| P99 往返 µs | 246.67 → 209.71 | 42.63 → 32.31 |
| 每次往返分配 B | 19184 → 19228.5 | 3742 → 2708 |
| 每次往返分配次数 | 61 → 63 | 46 → 30 |

UDP 每次往返的分配字节数下降约 27.6%。堆采样中创建计时器已退出前五个分配来源。CPU 采样主要集中在本机调度相关调用，无法据此推断手机功耗。TCP 的分配次数在上述并发配置下略有增加，另以 GOMAXPROCS=1、每轮固定 5000 次往返交替复测 6 轮，两版中位数均为 18473 B、52 次分配，吞吐 384.28 → 385.40 MB/s，P99 为 191.75 → 199.79 µs。

各轮差异较大。上述数据来自模拟对端和本地管道，只能用于比较该工作负载。分配字节数不等同于常驻内存，不能由此保证公网吞吐提升或尾延迟绝无回退。

## 联调范围

- 使用一次性 PostgreSQL 17，第一次综合回归的注册、在线入口更新、手动多路径调整、后台菜单隔离 4 项未通过。4 项单独复测通过，随后新建测试库全量复跑，网络脚本 47 项及部署和计费等附加 7 项在同一轮全部通过。首次异常原因未完全确认。该轮在线新增入口约 30.15 秒被发现，旧流保持连接，模拟静默丢包约 20.07 秒恢复。
- 独立的授权 QUIC 本机回环覆盖 TCP、UDP 单流和 32 流并发。2560 次计时回显和 66 次预热均逐包核验，包含预热的双向计费为 6302400 字节，与预期一致。
- 网络和桌面相关 Go 包竞态测试通过。Linux 无外网容器 TUN 验证两轮通过，含 DNS、IPv4、IPv6、TCP、UDP 及路由还原。
- 已编译 Linux amd64 Agent、Linux 和 Windows amd64 桌面端、macOS Go 桥。Android arm64 通过调试构建，iOS 和 tvOS 模拟器目标及 macOS 通过 Swift 类型检查。未签发正式安装包，未安装到用户设备。
- 本机长测每秒在固定 TCP 和 UDP 流上各完成一次 1200 字节回显，每 300 轮记录 Go 堆、协程数和最慢一对往返。需要看到最终 PASS 才算通过。休眠或退出登录可能影响进度。该测试未覆盖真实移动设备耗电、移动网络与公网带宽。

## 复测

在项目根目录执行。数据库相关命令仅使用指向专用、可清空的本机 fcp_lab 测试库的 FCP_TEST_DB。Linux 容器测试需要支持 TUN 的本地 Docker。

~~~sh
go test -race -count=1 ./network/... ./sdk/client ./sdk/terminal ./internal/desktopvpn ./apps/desktop
go test -run '^$' -cpu=4 -count=8 -bench '^BenchmarkFcpEcho$' -benchtime=1500ms -benchmem ./network/packet
go test -run '^|RouteIndex|SSRead|SSWrite|SamplerSockets' -benchmem ./network/packet ./network/policy ./network/service
bash tools/test-tun.sh
bash tools/test-network-stages.sh
go test -race -count=1 -v -run '^Test(DeploymentReview|Enrollment|MachineIsolation|AtomicUsageBatch|SpoolAndPeriod|QuotaAndRevocation|LineBilling|EfficiencyPath)$' ./internal/control
FCP_STACK_SOAK=24h go test -v -run '^TestStackSoak$' -count=1 -timeout=25h ./network/packet
~~~

## 发布前

在相同机型和网络下对照测试锁屏、切网、并发下载、视频和通话，记录吞吐、P95/P99、丢包、CPU、RSS、耗电、重连与计费。异常断流、计量差异、持续性能回退或积压增长均应暂停发布。先验证面板与旧 Agent 的兼容性，再灰度非关键节点和测试设备，回退时保留原计量目录和回执 ID。本轮未上线。
 -cpu=1 -count=6 -bench '^BenchmarkFcpEcho$/tcp' -benchtime=5000x -benchmem ./network/packet
go test -run '^|RouteIndex|SSRead|SSWrite|SamplerSockets' -benchmem ./network/packet ./network/policy ./network/service
bash tools/test-tun.sh
bash tools/test-network-stages.sh
go test -race -count=1 -v -run '^Test(DeploymentReview|Enrollment|MachineIsolation|AtomicUsageBatch|SpoolAndPeriod|QuotaAndRevocation|LineBilling|EfficiencyPath)$' ./internal/control
FCP_STACK_SOAK=24h go test -v -run '^TestStackSoak$' -count=1 -timeout=25h ./network/packet
~~~

## 发布前

在相同机型和网络下对照测试锁屏、切网、并发下载、视频和通话，记录吞吐、P95/P99、丢包、CPU、RSS、耗电、重连与计费。异常断流、计量差异、持续性能回退或积压增长均应暂停发布。先验证面板与旧 Agent 的兼容性，再灰度非关键节点和测试设备，回退时保留原计量目录和回执 ID。本轮未上线。
 -bench 'DNSRepeat|RouteIndex|SSRead|SSWrite|SamplerSockets' -benchmem ./network/packet ./network/policy ./network/service
bash tools/test-tun.sh
bash tools/test-network-stages.sh
go test -race -count=1 -v -run '^Test(DeploymentReview|Enrollment|MachineIsolation|AtomicUsageBatch|SpoolAndPeriod|QuotaAndRevocation|LineBilling|EfficiencyPath)$' ./internal/control
FCP_STACK_SOAK=24h go test -v -run '^TestStackSoak$' -count=1 -timeout=25h ./network/packet
~~~

## 发布前

在相同机型和网络下对照测试锁屏、切网、并发下载、视频和通话，记录吞吐、P95/P99、丢包、CPU、RSS、耗电、重连与计费。异常断流、计量差异、持续性能回退或积压增长均应暂停发布。先验证面板与旧 Agent 的兼容性，再灰度非关键节点和测试设备，回退时保留原计量目录和回执 ID。本轮未上线。
