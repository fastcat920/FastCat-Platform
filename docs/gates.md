# 验收与交付

按顺序通过后再进入下一阶段。每次记录提交、测试环境、结果、证据及阻塞项。编译、模拟器、真机和生产分别记录。仅自有测试数据，不借用旧平台的签名、密钥或服务。

| 阶段 | 必须通过的验收 |
|---|---|
| 1 独立性 | 干净环境可构建。Go 独立核心连接受控测试端，验证设备签名、UDP 与数据收发、拒绝错误身份。Android 与 Apple 扩展代码实际完成连接和签名。明确真机、UDP 与第三方出站缺口 |
| 2 业务闭环 | 套餐、用户、设备并发限额、两台独立连接、配置复制被拒绝、撤销一台、另一台可用、断网到期与用量幂等 |
| 3 线路 | 前置直转、隧道、自动选择、DNS 与分流、故障成员、两条路径、诊断及自动部署回滚 |
| 4 交易与终端 | 业务样例对账、扫码登录、支付回调幂等、桌面及移动六端正式支持设备真实安装、连接与升级 |
| 5 运营 | 坐席权限与用户限时授权、手动与云端纳管、重复创建保护、成本、告警及签名发布 |
| 6 切换 | 两次迁移演练、分批试用、账务及用量核平、回退验证、切流与旧系统退役。任何生产写入需要明确目标和窗口 |

代码与测试可在本地提交，不默认公开发布或修改已有项目。

## 验收范围调整及状态

按用户 2026-12-17 的确认，后续各阶段先按本地可验证范围依次验收。缺少的真机测试均保留为正式上线前必验项。测试支付、云端创建、切流和退役仅限隔离环境和测试数据。即使六阶段本地通过，也不能据此宣告生产环境已开通或允许清除旧系统。

| 已验证 | 证据 |
| --- | --- |
| 第一阶段，6612384 | [独立传输与移动端实验](phase-1.md) |
| 第二阶段，d800259 | [双端撤销与流量账](phase-2.md) |
| 第三阶段，5579737 | [双路径、故障处理与部署](phase-3.md) |
| 第四阶段，a47538f | [交易与六端客户端本地验收](phase-4.md) |
| 第四阶段变更，六端原生与同一份 OSS 配置 | [构建、真实运行与发布前缺口](native.md) |
| 第五阶段，55e6da0、d62db81 | [客服、资源、发布与告警](phase-5.md) |
| 原生端复验，617383b | [同一份 OSS、Apple 缓存和 Android 双栈系统隧道](native.md) |
| 第六阶段，7e3c572 | [两轮迁移演练、控制台部署和正式上线条件](phase-6.md) |
| 原生客户端和整个平台复验，7fcc945 | [六端冷启动、后台检查与全量回归](acceptance-local.json) |
| 六项补齐及整体验收，c3b2143 | [分阶段交付](delivery.md) · [六端联调、候选包和两轮迁移](acceptance-native.json) |

完整回归从 `bash tools/phase6.sh` 进入。系统安装、实机和跨端测试单独执行，见各阶段指引。未完成正式上线前的实机、支付、云、网络、真实数据及运维验收时，保持 `local-only`。

## 复核本地结果

[本地验收摘要](acceptance-local.json) 保留第一轮构建和多组独立试验。后续六项的结果见[补齐记录](delivery.md)。`bootstrap_sha256` 是包内公开引导文件摘要。`document_digests` 是同一组运行测试中两版签名配置正文的摘要。两者用途不同。每次重跑都会重新生成隔离签名和测试服务地址。

下表中的路径均相对仓库根目录。执行前先建独立的 `build/evidence` 目录。不同测试按[原生客户端说明](native.md)准备各自的设备和临时服务，分开执行。只有六端自动更新用同一套正在运行的体验服务。

| 文件 | 采集方式 |
| --- | --- |
| `packages.json` | 在干净的本地提交执行 `bash tools/ci-build.sh all` 和 `bash tools/ci-build.sh verify`，复制本次 `summary.json`。保留完整候选包目录 |
| `clients/config.log` 和 12 份结果 | 捕获 `FCP_RUN_DESKTOP=1 bash tools/test-config-change.sh` 的输出。将本次六个平台的 `build/ui/*-fresh.txt`、`build/ui/*-resume.txt` 与日志放在一起，之后再运行其他设备测试 |
| `vpn.log` | 捕获 `FCP_BG_CHECK=1 bash tools/test-android-vpn.sh` 的输出。该步骤仅限专用模拟器 |
| `desk.log` | 用全新的本机回环体验环境构建 iOS 用户端与坐席端。按顺序捕获 `bash tools/test-apple.sh iphonesimulator fresh` 和 `bash tools/test-desk.sh` 的输出 |
| `upgrade/upgrade.log`、`upgrade/origin.log` | 在专用 Android 模拟器按[分发文档](distribution.md)执行撤回再放开的调试包升级。保存脚本输出与对应的本地源站日志 |
| `candidate.json`、`checks.json` | 使用同一构建号执行 `bash tools/ci-services.sh`。分别传入客户端目录与服务目录中的清单原路径，文件保留在各自清单旁 |
| `gates.log` | 按[第六阶段](phase-6.md)准备隔离环境，捕获 `FCP_DRILL_ACCOUNTS=5000 bash tools/phase6.sh` 的输出 |

各命令应成功退出，保留完整输出。原始文件可能含有临时标识和本机路径，只留在本机。下列命令只汇总已有证据，不会操作设备或启动服务。缺项、六端结果不一致、没有观察到配置变化、迁移数额不符等情况会返回非零状态。

```sh
python3 tools/acceptance-report.py \
  --packages build/evidence/packages.json \
  --clients build/evidence/clients \
  --vpn build/evidence/vpn.log \
  --desk build/evidence/desk.log \
  --gates build/evidence/gates.log \
  --upgrade build/evidence/upgrade \
  --candidate build/candidates/candidate.json \
  --services build/service-check/checks.json
```

客户端候选包和服务端工具必须对应同一干净提交、版本和构建号。调试应用的升级、系统 VPN、六端联调和坐席联调独立运行，各自保留构建号。汇总工具会重新计算 15 份客户端文件和 14 份服务工具的大小与摘要。

摘要只能说明本地测试覆盖范围，无法代替正式签名、真实分发渠道和系统路由的实机验收。
