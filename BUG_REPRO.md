# BUG_REPRO

> Bug: bug2
> task_type: diagnosis
> source_session_id: f9904d26-882b-4f05-adcb-d119845d8fc8

## 现象

先不要改代码。我们的通配订阅（stream 名传空字符串）能正常注册，但 topic 成功 append 后它一条通知也收不到；换成精确 stream 名就正常。同时压测中还捕获到下面的 race 报告。请给出具体文件、函数、机制和可重复的证据，不要写业务源码。

## 复现步骤

1. 从 `bug2_main` 初始快照准备 Go 1.22 环境。
2. 由本地流程安装当前 Bug 的评分测试；测试模型不可读取 `_v6/` 或其他 Bug 资料。
3. 在项目根目录执行下方验证命令。
4. 记录命令退出状态以及测试输出。

## 预期结果

系统应满足上文描述的公开行为契约；专项验证命令应通过并返回退出码 0，并且不应出现数据竞争报告。

## 修复前实际结果

测试模型的真实做题轨迹中，专项测试未通过：

```text
      /usr/local/go/src/testing/testing.go:2101 +0x34
Goroutine 7 (running) created at:
  github.com/nineteen1026-pixel/logspine/internal/subscribe.TestReproHasSubscribersRace()
      <项目目录>:20 +0x288
  testing.tRunner()
      /usr/local/go/src/testing/testing.go:2036 +0x164
  testing.(*T).Run.gowrap1()
      /usr/local/go/src/testing/testing.go:2101 +0x34
==================
==================
WARNING: DATA RACE
Write at 0x00c000182fc0 by goroutine 8:
  runtime.mapassign_fast64ptr()
      /usr/local/go/src/internal/runtime/maps/runtime_fast64.go:374 +0x38c
  github.com/nineteen1026-pixel/logspine/internal/subscribe.(*Registry).Unsubscribe()
      <项目目录>:108 +0x70
  github.com/nineteen1026-pixel/logspine/internal/subscribe.TestReproHasSubscribersRace.func2()
      <项目目录>:30 +0xa0
Previous read at 0x00c000182fc0 by goroutine 7:
  runtime.(*linearAlloc).alloc()
      /usr/local/go/src/runtime/malloc.go:2448 +0x14c
  github.com/nineteen1026-pixel/logspine/internal/subscribe.(*Registry).HasSubscribers()
      <项目目录>:157 +0xdc
  github.com/nineteen1026-pixel/logspine/internal/subscribe.TestReproHasSubscribersRace.func1()
      <项目目录>:23 +0xa8
Goroutine 8 (running) created at:
  github.com/nineteen1026-pixel/logspine/internal/subscribe.TestReproHasSubscribersRace()
      <项目目录>:26 +0x320
  testing.tRunner()
      /usr/local/go/src/testing/testing.go:2036 +0x164
  testing.(*T).Run.gowrap1()
      /usr/local/go/src/testing/testing.go:2101 +0x34
```

## 验证命令

```bash
go test ./internal/subscribe -race -overlay /tmp/overlay.json -count=20 -run '^TestVerifySubscribeConcurrent$'
```

## 轨迹实际执行的命令

```bash
go test ./internal/subscribe/ -race -run TestReproHasSubscribersRace -count=1 2>&1 | head -60
```

> 该 diagnosis 轨迹执行的是同一目标包中的真实复现测试；其 `-run` 名称与官方 VERIFY_TEST 不同，规范命令仍以 `meta.env` 为准。

## 说明

本文档在测试模型完成当前 Bug 后生成，内容来自该条真实 user_query 与测试轨迹。文档不包含根因、修复方案、正确实现或其他 Bug 的信息。
