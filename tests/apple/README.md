# 快猫 Apple 客户端离线回归

在 macOS 安装 Xcode，运行以下命令检查会话阅读、引用手势、订单、消息中心、首页翻页和刷新时序。

```bash
bash tools/test-apple-ui-state.sh
```

界面用例使用 XcodeGen 和 iOS 17 及以上 iPhone 模拟器。选择一台单独的测试模拟器，保持系统默认字号和竖屏，打开软件键盘，使用中文或英文界面。常规自动翻页用例需要允许动态效果。命令会在该模拟器中依次运行「快猫演示」和「客服会话演示」。两个应用使用独立标识，界面来自正式源码，数据来自本目录的模拟实现。

```bash
xcrun simctl list devices available
FCP_IOS_SIM='<模拟器标识>' bash tools/test-apple-ui-state.sh
```

- `ClientStateTests.swift` 用固定边界值验证 Swift 状态变化，可独立于应用工程运行。
- `InterfaceTests/InterfaceTests.swift` 用 XCUITest 触发滚动、取消返回、旋转、下单、切换优惠券、跨设备已读、输入和引用。所有请求由进程内的演示 API 处理。
- `testLargeLogin` 检查英文大字号时密码提示的位置、语言与客服入口的点击范围、注册和找回密码两个按钮能否独立点击。窄屏需滚动时同时检查首屏和下方的文字裁切，保留 `login-xxl` 截图。
- `testBulletinLoop` 单独核对自动轮播、手动翻页与循环。
- `testBulletinCancel` 仅对这项用例传入 `-ManualBulletins` 暂停自动翻页。先横滑 110 pt 到第 2 页，接着短滑 23 pt，核对页码仍为 2/5、详情未打开，再验证点击能进入详情。
- `testBulletinVertical` 和 `testTabRefresh` 分别从公告与空白区域下拉屏高的 44%，检查概览请求次数。指示器出现时仍可能没有达到刷新条件，不能单凭动画判断。
- `testSupportNoticeRoute` 仅在演示包用 `-NoticeCheck` 模拟点按已解析的通知目的地。旧会话标识应返回消息中心，当前会话标识应进入第一个未读气泡。读到底后检查桌面角标所用的本地总数和消息中心各自保留 2 条。此用例不发送系统通知，也不设置真实桌面角标。
- `testSupportRootBadge` 在 Xcode 测试结果中保留初始、部分已读、已读到底三个首页标签截图。首页数字应与文件名中的预期值一致。会话数据比首页缓存更新，打开会话后未读数可能先上升。
- `testChatBadgeSizes` 在同一行摆放无数字、1、99、99+ 四个对照样例，检查数字读值、布局与底边点击。截图附件名为 `chat-badge-sizes`。实际会话只使用一个下移入口。
- `testChatEarlier` 检查插入更早的记录后，第 16 条气泡仍可见且偏移不超过 3 pt，保留 `page-before` 和 `page-after` 截图。客服先插入本地缓存，再取模拟远端记录。
- 会话的可见下沿取最上方控件的顶边。客服端测量含「快捷回复」的横向工具条，用户端取输入框和发送按钮中更高的上沿。键盘或面板切换后重新测量。
- `testChatReturn` 从第 74 条点引用进入第 5 条，触发跨页加载，检查唯一的下移按钮能返回引用位置。`testChatNestedReturn` 从第 74 条依次查看第 40、5 条，点一次返回第 40 条。再手动滚到底部，往回翻阅时按钮应恢复为「查看最新消息」。
- `testChatTallTail` 使用已读的 32 行长消息，保留 `tail-at-rest` 截图。初始末行在工具区上方且无下移按钮。快滑、从正文慢拖、从空白处慢拖都应显示下移按钮。点按后，末行应回到原位置，允许 2 pt 误差。
- `testChatSwitchAtTail` 和 `testChatSwitchInHistory` 分别定位到末条和历史中的同一条消息，连续切换表情与文字键盘 30 次。每次对比消息和输入框的纵坐标，误差均不超过 1 pt。点消息区收起后，二者应回到打开前的位置，下移按钮仍反映原有阅读状态。
- `testChatKeyboardHeight` 核对两种输入方式的上沿，以及切回系统键盘后的高度。使用简体拼音复测时，检查 `keyboard-before`、`emoji-panel` 和 `keyboard-return-*` 截图，确认空输入及插入表情后候选栏都在。面板进入系统键盘窗口后，自动化可能继续识别到键盘，改用表情按钮和面板位置判断切换是否成功。
- `testChatPanelFirst` 从未弹出过键盘的会话直接选择表情，核对插入、滚动、删除、点击输入框切换及点外部收起。`testChatPanelRotation` 在面板展开时横竖屏往返，检查面板尺寸和输入框回位。
- `testChatSend` 先从未读处发送，确认出现表情网格、切回系统键盘，继续输入后再发送。两条都应在会话可见下沿以上，第二条发送后保留 `tail-sent` 截图。
- `testChatKeyboardWhilePending` 收起键盘后再发送，确认气泡已到达底部，随后重新打开键盘，检查标有「发送中」的气泡仍可见，保留 `tail-pending` 截图。
- `testChatScrollDuringSend` 使用 12 秒的模拟确认延迟。先输入下一条草稿，再在可见消息区域内回看历史。确认前后检查发送按钮状态，确认后核对草稿和阅读位置，最后点下移按钮。手势定位到 `chat.timeline`。系统候选条也会被识别为滚动视图，不能按顺序查找。模拟输入期间需要等待键盘显示且编辑框高度位置稳定。聊天滚动区域延伸至屏幕底部，键盘打开时用区域中点开始滑动可能会碰到键盘。
- `Preview/Fixture.swift` 用虚构的序号、日期、套餐和会话生成测试输入。它不读取真实配置。另一个设备的操作由测试按钮模拟。
- `Staff/StaffPreview.swift` 只在模拟器中承载员工分支的会话页。这里不覆盖员工登录、后台分配和真实推送。
- `Preview/DemoCapture.swift` 仅编入独立用户演示包，默认关闭。指定 `-RecordPreview` 后由演示包主动滚动，录制本应用窗口，到期或切到后台就停止。录制内容没有键盘、系统界面、其他应用或音频。滚动时长、内存采样和回调间隔包含录制开销。

生成的 Xcode 工程、编译缓存和测试结果保留在本地 `build/` 下。仅运行离线测试无需安装或启动正式客户端，不需要提供账号、密钥或线上接口。
