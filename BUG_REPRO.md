# BUG_REPRO

> Bug: bug6
> task_type: diagnosis
> answer_session_id: 69e6dd6b-32db-4b59-92c3-af5def7b2c95
> pre_fix_session_id: b3a0b4d5-3a9c-46ed-a3c0-3dd0569ab447

## 现象

先只定位和取证，不要改项目源码或项目测试。请检查两个相互独立的失败场景：cursor 的 Source 已经推进高水位，但一次读取暂时返回空批次时，Next 会 panic；journal 的目录参数如果实际指向普通文件，Open 却可能返回 nil error 和一个不能安全使用的对象。请分别说明两处 API 契约怎样失效，并用临时目录中的自建复现给出证据。

## 复现步骤

1. 从 `bug6_main` 初始快照准备 Go 1.22 环境。
2. 正式验证使用隔离保存的评分测试；做题模型不可读取 `_v6/`、评分测试或其他 Bug 资料。
3. 在 BUG_BASE 上执行下方正式验证命令。
4. 记录命令退出状态以及测试输出。

## 预期结果

系统应满足上文描述的公开行为契约；专项验证命令应通过并返回退出码 0，并且不应出现数据竞争报告。

## 修复前实际结果

在 BUG_BASE 上独立执行的 pre_fix 正式取证中，专项测试未通过：

```text
    --- FAIL: TestVerifyCursorNil/empty_source_result_does_not_panic (0.00s)
        zz_verify_test.go:31: Next panicked on an empty source result: runtime error: index out of range [0] with length 0
    --- FAIL: TestVerifyCursorNil/failed_journal_open_returns_error (0.00s)
        zz_verify_test.go:47: journal.Open = (&{{{{} {0 0}} 0 0 {{} 0} {{} 0}} /var/folders/ct/h75_7bx50cd477c23j10n0480000gp/T/TestVerifyCursorNilfailed_journal_open_returns_error860271567/001/stream 0 0 <nil> <nil> <nil> <nil> <nil> <nil> 0 false 0 false}, <nil>), want (nil, error)
--- FAIL: TestVerifyCursorNil (0.00s)
    --- FAIL: TestVerifyCursorNil/empty_source_result_does_not_panic (0.00s)
        zz_verify_test.go:31: Next panicked on an empty source result: runtime error: index out of range [0] with length 0
    --- FAIL: TestVerifyCursorNil/failed_journal_open_returns_error (0.00s)
        zz_verify_test.go:47: journal.Open = (&{{{{} {0 0}} 0 0 {{} 0} {{} 0}} /var/folders/ct/h75_7bx50cd477c23j10n0480000gp/T/TestVerifyCursorNilfailed_journal_open_returns_error4080163294/001/stream 0 0 <nil> <nil> <nil> <nil> <nil> <nil> 0 false 0 false}, <nil>), want (nil, error)
--- FAIL: TestVerifyCursorNil (0.00s)
    --- FAIL: TestVerifyCursorNil/empty_source_result_does_not_panic (0.00s)
        zz_verify_test.go:31: Next panicked on an empty source result: runtime error: index out of range [0] with length 0
    --- FAIL: TestVerifyCursorNil/failed_journal_open_returns_error (0.00s)
        zz_verify_test.go:47: journal.Open = (&{{{{} {0 0}} 0 0 {{} 0} {{} 0}} /var/folders/ct/h75_7bx50cd477c23j10n0480000gp/T/TestVerifyCursorNilfailed_journal_open_returns_error3473092453/001/stream 0 0 <nil> <nil> <nil> <nil> <nil> <nil> 0 false 0 false}, <nil>), want (nil, error)
--- FAIL: TestVerifyCursorNil (0.00s)
    --- FAIL: TestVerifyCursorNil/empty_source_result_does_not_panic (0.00s)
        zz_verify_test.go:31: Next panicked on an empty source result: runtime error: index out of range [0] with length 0
    --- FAIL: TestVerifyCursorNil/failed_journal_open_returns_error (0.00s)
        zz_verify_test.go:47: journal.Open = (&{{{{} {0 0}} 0 0 {{} 0} {{} 0}} /var/folders/ct/h75_7bx50cd477c23j10n0480000gp/T/TestVerifyCursorNilfailed_journal_open_returns_error2606315628/001/stream 0 0 <nil> <nil> <nil> <nil> <nil> <nil> 0 false 0 false}, <nil>), want (nil, error)
--- FAIL: TestVerifyCursorNil (0.00s)
    --- FAIL: TestVerifyCursorNil/empty_source_result_does_not_panic (0.00s)
        zz_verify_test.go:31: Next panicked on an empty source result: runtime error: index out of range [0] with length 0
    --- FAIL: TestVerifyCursorNil/failed_journal_open_returns_error (0.00s)
        zz_verify_test.go:47: journal.Open = (&{{{{} {0 0}} 0 0 {{} 0} {{} 0}} /var/folders/ct/h75_7bx50cd477c23j10n0480000gp/T/TestVerifyCursorNilfailed_journal_open_returns_error3314351719/001/stream 0 0 <nil> <nil> <nil> <nil> <nil> <nil> 0 false 0 false}, <nil>), want (nil, error)
--- FAIL: TestVerifyCursorNil (0.00s)
    --- FAIL: TestVerifyCursorNil/empty_source_result_does_not_panic (0.00s)
        zz_verify_test.go:31: Next panicked on an empty source result: runtime error: index out of range [0] with length 0
    --- FAIL: TestVerifyCursorNil/failed_journal_open_returns_error (0.00s)
        zz_verify_test.go:47: journal.Open = (&{{{{} {0 0}} 0 0 {{} 0} {{} 0}} /var/folders/ct/h75_7bx50cd477c23j10n0480000gp/T/TestVerifyCursorNilfailed_journal_open_returns_error1101708416/001/stream 0 0 <nil> <nil> <nil> <nil> <nil> <nil> 0 false 0 false}, <nil>), want (nil, error)
FAIL
FAIL	github.com/nineteen1026-pixel/logspine/internal/cursor	0.580s
FAIL
```

## 验证命令（pre_fix 正式取证）

```bash
go test ./internal/cursor -race -overlay /tmp/overlay.json -count=20 -run '^TestVerifyCursorNil$'
```

## pre_fix 轨迹实际执行的命令

```bash
go test ./internal/cursor -race -overlay /var/folders/ct/h75_7bx50cd477c23j10n0480000gp/T//logspine-v6-bug6-pre.0hYDLt/overlay.json -count=20 -run '^TestVerifyCursorNil$'
```

## 说明

本文档在测试模型完成当前任务后生成：现象来自真实 user_query，失败结果来自 BUG_BASE 上独立完成的 pre_fix 正式取证。做题轨迹是否执行公开复现测试不影响本文档生成；post_fix green 由 verify_result 单独记录。文档不包含根因、修复方案、正确实现或其他 Bug 的信息。
