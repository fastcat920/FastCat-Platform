# 05 旧客户端只读接口与订阅

兼容入口需独立装配并配置过渡截止时间，原服务默认不开启。只识别受信任的旧会话清单，或后续接入的设备网关记录。旧版业务令牌、旧订阅链接、新设备登录凭据分离。返回的订阅地址来自显式配置的 HTTPS 地址。旧直连订阅凭据需单独核准后启用。订阅令牌不能兑换账户。停用、到期、流量耗尽、权限组不匹配时不发节点。

- 接入旧版账户、订阅信息、订单列表及分页、详情和状态查询。旧版购买及续费用会员中心或新版客户端引导，默认不允许旧客户端调用本地写入 API。旧安装包是否显示可点击链接取决于原生错误展示，需真机核对。旧版设备登录和设备列表在第七阶段验证。
- 只收录经过核准的 FCN v1–v4 结构，单独映射主备入口、组、排序、客户端策略及固定指纹。明文入口地址须从受信任的旧站离线导出，不能用缺失地址回退到未核准的地址。
- 旧面板的 UaClassifierService、NodeEntryPoolService 静态策略函数、FastCatV1、ClashMeta、FastCatSubscriptionCipher 和默认规则模板用于本地兼容生成。演练使用临时密钥，子进程通过标准输入接收参数，限制时长、内存和并发。不能将逐请求 PHP CLI 演练适配器直接视为生产吞吐结论。
- 新版客户端没有增加二次版本筛选。旧站自定义模板、非标准协议、动态自动授权、订阅域名、旧签名和订阅密钥、隐藏与父子关系、完整设备网关策略均须按实机环境复验。无法用演练证明旧版所有菜单无差异。

## 验收

```sh
python3 -B tests/migration/test_nodes.py
python3 -B tests/migration/test_nodes.py --fixture | python3 -B tools/fcboard/normalize.py | go run ./cmd/fcboard-lab
(cd tests/migration/dart && dart pub get --offline)
export FCBOARD_DART="$(command -v dart)"
go test -count=1 ./internal/control -run '^TestFCBoard(Client|LegacySub|Portal|Entry)'
```

3 项转换、17 项累计迁移测试及补充的 4 项专项测试通过。实际使用旧 FastCatAPP 的 Dart 解码器和 YAML 解析器验证 iOS 主备与 Android 主入口场景。拒绝撤销会话、非授权组、不可见版本、未验证指纹、异常父子关系和旧版写入。合成数据和模拟 User-Agent 无法证明真实设备及生产配置兼容。
