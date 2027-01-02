# 03 套餐、个人权益与流量周期

使用独立业务表投影。套餐总量按 GiB 换算一次，用户 transfer_enable、u、d 保持原有字节，已用总量仍为 u+d。保留超额记录，避免迁移时赠送流量。套餐与权限组保留旧库数字编号，关联订单和授权仍使用稳定的内部键。个人差异作为当前订阅快照保留，单独核准过的独立权益才跨套餐生效。

- 按用户选择，旧账户设备上限为空或 0 以 held_devices=0 表示不限台数。普通新套餐表单仍限 1–200 台，换套餐清除旧订阅快照。有限的待支付降档订单仍约束新增设备。原套餐无限额时保留旧用户的不限设备权益，新购按新面板设备上限执行，导入后请检查新购设备数。待网关导入时，核准个人设备覆盖。
- 未开通、到期、已超额、停用、已删除和永久有效分开。永久有效使用上海时间 9999 年最后一秒作为兼容值，保留原始空到期日，不参与自动重置和原套餐续期。客户端展示另行验证。无套餐却有效、有套餐但额度为零、未知组和超范围数据需核准，不能静默提高额度或开放线路。
- 首次切换基准为已经结清旧定时任务的快照时刻。沿用上海日历月初、到期日、永不重置、年初及到期月日五类重置。计时数据独立存储，过渡登录关闭后仍按原周期运行。短月及闰年按原到期日锚定。自动跳过已提前消耗的周期，不补发过期权益。显式指定套餐重置方式优先。全局 3 的旧任务可能贯穿至 4，必须先核准相关计划。
- 原销售、续费、限购和一次性售价等保存在原始套餐记录。纯数据迁移在存在受支持的周期价格时沿用销售及续费状态。无节点的套餐可以在商店销售，管理员为权限组启用线路后用户才能连接。无可用周期价格及旧接口兼容模式导入的套餐保持下架。开放前必须核准商品销售规则、线路覆盖、支付和历史剩余价值，不能把一次性、限购或重置价格变成新的可售月付。

## 验收

```sh
php tests/migration/periods.php > ../dates.jsonl
export FCBOARD_PHP_GOLDEN="$PWD/../dates.jsonl"
python3 -B tests/migration/test_rights.py
python3 -B tests/migration/test_rights.py --fixture | python3 -B tools/fcboard/normalize.py | go run ./cmd/fcboard-lab
go test -count=1 ./internal/control -run '^Test(FCBoard|StoreLifecycle|PlanGroupSync|PlanSwitchPolicy|DeviceReturningSlot|CreditAdvance|SpoolAndPeriod|UnifiedPlanSave|MarketingGiftPlan|RegistrationRace)'
```

3 个 Python 用例、20 个 Go 用例通过。441 组与原版 NewTrafficPeriod.php 直接比较的重置及提前开启周期样本一致，包括短月、闰年、暂停、年初和最后一个周期。真实旧库、时区、定时任务执行时间和网关覆盖尚待正式切换前核实。
