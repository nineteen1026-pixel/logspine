# BUG_REPRO

> Bug: bug6
> task_type: diagnosis
> source_session_id: c722a116-d9b7-4549-a290-ac32dadc865b

## 现象

先只定位和取证，不要改源码。请检查两个相互独立的失败场景：cursor 的 Source 已经推进高水位，但一次读取暂时返回空批次时，`Next` 会 panic；journal 的目录参数如果实际指向普通文件，`Open` 却可能返回 nil error 和一个不能安全使用的对象。请分别说明两处 API 契约哪里被破坏，并用可重复测试证明。诊断结论必须包含下面命令的原始输出；不要只做源码阅读，测试完成后停止：go test ./internal/cursor -race -overlay /tmp/overlay.json -count=20 -run '^TestVerifyCursorNil$'

## 复现步骤

1. 从 `bug6_main` 初始快照准备 Go 1.22 环境。
2. 由本地流程安装当前 Bug 的评分测试；测试模型不可读取 `_v6/` 或其他 Bug 资料。
3. 在项目根目录执行下方验证命令。
4. 记录命令退出状态以及测试输出。

## 预期结果

系统应满足上文描述的公开行为契约；专项验证命令应通过并返回退出码 0，并且不应出现数据竞争报告。

## 修复前实际结果

测试模型的真实做题轨迹中，专项测试未通过：

```text
--- FAIL: TestVerifyCursorNil (0.00s)
panic: runtime error: index out of range [0] with length 0 [recovered, repanicked]
goroutine 18 [running]:
testing.tRunner.func1.2({0x100ba6b60, 0xc000132060})
	/usr/local/go/src/testing/testing.go:1974 +0x2b8
testing.tRunner.func1()
	/usr/local/go/src/testing/testing.go:1977 +0x460
panic({0x100ba6b60?, 0xc000132060?})
	/usr/local/go/src/runtime/panic.go:860 +0x12c
github.com/nineteen1026-pixel/logspine/internal/cursor.(*Cursor).fill(0xc0001461e0, 0x4)
	<项目目录>:136 +0x30c
github.com/nineteen1026-pixel/logspine/internal/cursor.(*Cursor).Next(0xc0001461e0)
	<项目目录>:156 +0xbc
github.com/nineteen1026-pixel/logspine/internal/cursor_test.TestVerifyCursorNil(0xc000176488)
	<项目目录>:66 +0xc8
testing.tRunner(0xc000176488, 0x100bb82d0)
	/usr/local/go/src/testing/testing.go:2036 +0x168
created by testing.(*T).Run in goroutine 1
	/usr/local/go/src/testing/testing.go:2101 +0x7c0
FAIL	github.com/nineteen1026-pixel/logspine/internal/cursor	0.569s
FAIL
```

## 验证命令

```bash
go test ./internal/cursor -race -overlay /tmp/overlay.json -count=20 -run '^TestVerifyCursorNil$'
```

## 轨迹实际执行的命令

```bash
go test ./internal/cursor -race -overlay /tmp/overlay.json -count=20 -run '^TestVerifyCursorNil$' 2>&1 | head -80
```

> 该 diagnosis 轨迹执行的是同一目标包中的真实复现测试；其 `-run` 名称与官方 VERIFY_TEST 不同，规范命令仍以 `meta.env` 为准。

## 说明

本文档在测试模型完成当前 Bug 后生成，内容来自该条真实 user_query 与测试轨迹。文档不包含根因、修复方案、正确实现或其他 Bug 的信息。
