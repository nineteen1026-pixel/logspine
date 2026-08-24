# BUG_REPRO

> Bug: bug2
> task_type: diagnosis
> answer_session_id: 41b62e00-4949-41f2-80da-996c260c77e6
> pre_fix_session_id: bee8078e-5f02-4c52-9f0e-640a0bf12360

## 现象

先不要改代码。我们的通配订阅（stream 名传空字符串）能正常注册，但 topic 成功 append 后它一条通知也收不到；换成精确 stream 名就正常。并发压测还会出现不稳定的订阅状态。请给出具体文件、函数、机制和可重复的证据，不要写业务源码或项目测试文件。

## 复现步骤

1. 从 `bug2_main` 初始快照准备 Go 1.22 环境。
2. 正式验证使用隔离保存的评分测试；做题模型不可读取 `_v6/`、评分测试或其他 Bug 资料。
3. 在 BUG_BASE 上执行下方正式验证命令。
4. 记录命令退出状态以及测试输出。

## 预期结果

系统应满足上文描述的公开行为契约；专项验证命令应通过并返回退出码 0，并且不应出现数据竞争报告。

## 修复前实际结果

在 BUG_BASE 上独立执行的 pre_fix 正式取证中，专项测试未通过：

```text
      <项目目录>:53 +0xa4
Goroutine 19 (running) created at:
  github.com/nineteen1026-pixel/logspine/internal/subscribe_test.TestVerifySubscribeConcurrent.func2()
      <项目目录>:44 +0x278
  testing.tRunner()
      /usr/local/go/src/testing/testing.go:2036 +0x164
  testing.(*T).Run.gowrap1()
      /usr/local/go/src/testing/testing.go:2101 +0x34
Goroutine 20 (running) created at:
  github.com/nineteen1026-pixel/logspine/internal/subscribe_test.TestVerifySubscribeConcurrent.func2()
      <项目目录>:50 +0x310
  testing.tRunner()
      /usr/local/go/src/testing/testing.go:2036 +0x164
  testing.(*T).Run.gowrap1()
      /usr/local/go/src/testing/testing.go:2101 +0x34
==================
--- FAIL: TestVerifySubscribeConcurrent (0.03s)
    --- FAIL: TestVerifySubscribeConcurrent/wildcard_subscriber_receives_append (0.03s)
        zz_verify_test.go:36: wildcard subscriber missed the append notification
    --- FAIL: TestVerifySubscribeConcurrent/subscriber_lookup_is_race_safe (0.00s)
        testing.go:1712: race detected during execution of test
panic: runtime error: invalid memory address or nil pointer dereference
[signal SIGSEGV: segmentation violation code=0x2 addr=0x0 pc=0x10023e320]
goroutine 47 [running]:
github.com/nineteen1026-pixel/logspine/internal/subscribe.(*Registry).HasSubscribers(...)
	<项目目录>:158
github.com/nineteen1026-pixel/logspine/internal/subscribe_test.TestVerifySubscribeConcurrent.func2.1()
	<项目目录>:47 +0x140
created by github.com/nineteen1026-pixel/logspine/internal/subscribe_test.TestVerifySubscribeConcurrent.func2 in goroutine 46
	<项目目录>:44 +0x27c
FAIL	github.com/nineteen1026-pixel/logspine/internal/subscribe	0.596s
FAIL
```

## 验证命令（pre_fix 正式取证）

```bash
go test ./internal/subscribe -race -overlay /tmp/overlay.json -count=20 -run '^TestVerifySubscribeConcurrent$'
```

## pre_fix 轨迹实际执行的命令

```bash
go test ./internal/subscribe -race -overlay /var/folders/ct/h75_7bx50cd477c23j10n0480000gp/T//logspine-v6-bug2-pre.xdYIHm/overlay.json -count=20 -run '^TestVerifySubscribeConcurrent$'
```

## 说明

本文档在测试模型完成当前任务后生成：现象来自真实 user_query，失败结果来自 BUG_BASE 上独立完成的 pre_fix 正式取证。做题轨迹是否执行公开复现测试不影响本文档生成；post_fix green 由 verify_result 单独记录。文档不包含根因、修复方案、正确实现或其他 Bug 的信息。
