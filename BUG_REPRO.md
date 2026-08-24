# BUG_REPRO

> Bug: bug9
> task_type: bugfix
> answer_session_id: a5a1361c-f9d5-492e-b7bf-69452373c57d
> pre_fix_session_id: 8c331d20-bb88-4d44-95f6-7cd5485e07e9

## 现象

保留策略在临界值上提前清理数据：sealed segment 恰好存活 1 小时时就被删除，但规则应该是超过 1 小时才删除；另外 journal 暴露的 segment EndOffset 比 NextOffset 少 1，使排他上界被错误地当成包含上界。请修正这两个边界问题，确保刚好达到保留上限的数据仍保留，并保持其他 journal 与 retention 行为不回归。请基于实现代码自行定位、复现和验证。

## 复现步骤

1. 从 `bug9_main` 初始快照准备 Go 1.22 环境。
2. 正式验证使用隔离保存的评分测试；做题模型不可读取 `_v6/`、评分测试或其他 Bug 资料。
3. 在 BUG_BASE 上执行下方正式验证命令。
4. 记录命令退出状态以及测试输出。

## 预期结果

系统应满足上文描述的公开行为契约；专项验证命令应通过并返回退出码 0，并且不应出现数据竞争报告。

## 修复前实际结果

在 BUG_BASE 上独立执行的 pre_fix 正式取证中，专项测试未通过：

```text
    --- FAIL: TestVerifyRetentionBoundary/journal_reports_exclusive_end_offset (0.03s)
        zz_verify_test.go:27: Segments = [{BaseOffset:0 EndOffset:2 Bytes:78 CreatedUnixNano:1787557491086780000 Sealed:false}], NextOffset = 3
    --- FAIL: TestVerifyRetentionBoundary/exact_max_age_is_retained (0.00s)
        zz_verify_test.go:40: segment at exact MaxAge was deleted: [{BaseOffset:0 EndOffset:10 Bytes:100 CreatedUnixNano:1704063600000000000 Sealed:true}]
--- FAIL: TestVerifyRetentionBoundary (0.03s)
    --- FAIL: TestVerifyRetentionBoundary/journal_reports_exclusive_end_offset (0.03s)
        zz_verify_test.go:27: Segments = [{BaseOffset:0 EndOffset:2 Bytes:78 CreatedUnixNano:1787557491117787000 Sealed:false}], NextOffset = 3
    --- FAIL: TestVerifyRetentionBoundary/exact_max_age_is_retained (0.00s)
        zz_verify_test.go:40: segment at exact MaxAge was deleted: [{BaseOffset:0 EndOffset:10 Bytes:100 CreatedUnixNano:1704063600000000000 Sealed:true}]
--- FAIL: TestVerifyRetentionBoundary (0.03s)
    --- FAIL: TestVerifyRetentionBoundary/journal_reports_exclusive_end_offset (0.03s)
        zz_verify_test.go:27: Segments = [{BaseOffset:0 EndOffset:2 Bytes:78 CreatedUnixNano:1787557491151828000 Sealed:false}], NextOffset = 3
    --- FAIL: TestVerifyRetentionBoundary/exact_max_age_is_retained (0.00s)
        zz_verify_test.go:40: segment at exact MaxAge was deleted: [{BaseOffset:0 EndOffset:10 Bytes:100 CreatedUnixNano:1704063600000000000 Sealed:true}]
--- FAIL: TestVerifyRetentionBoundary (0.03s)
    --- FAIL: TestVerifyRetentionBoundary/journal_reports_exclusive_end_offset (0.03s)
        zz_verify_test.go:27: Segments = [{BaseOffset:0 EndOffset:2 Bytes:78 CreatedUnixNano:1787557491182084000 Sealed:false}], NextOffset = 3
    --- FAIL: TestVerifyRetentionBoundary/exact_max_age_is_retained (0.00s)
        zz_verify_test.go:40: segment at exact MaxAge was deleted: [{BaseOffset:0 EndOffset:10 Bytes:100 CreatedUnixNano:1704063600000000000 Sealed:true}]
--- FAIL: TestVerifyRetentionBoundary (0.04s)
    --- FAIL: TestVerifyRetentionBoundary/journal_reports_exclusive_end_offset (0.03s)
        zz_verify_test.go:27: Segments = [{BaseOffset:0 EndOffset:2 Bytes:78 CreatedUnixNano:1787557491210949000 Sealed:false}], NextOffset = 3
    --- FAIL: TestVerifyRetentionBoundary/exact_max_age_is_retained (0.00s)
        zz_verify_test.go:40: segment at exact MaxAge was deleted: [{BaseOffset:0 EndOffset:10 Bytes:100 CreatedUnixNano:1704063600000000000 Sealed:true}]
--- FAIL: TestVerifyRetentionBoundary (0.05s)
    --- FAIL: TestVerifyRetentionBoundary/journal_reports_exclusive_end_offset (0.05s)
        zz_verify_test.go:27: Segments = [{BaseOffset:0 EndOffset:2 Bytes:78 CreatedUnixNano:1787557491248607000 Sealed:false}], NextOffset = 3
    --- FAIL: TestVerifyRetentionBoundary/exact_max_age_is_retained (0.00s)
        zz_verify_test.go:40: segment at exact MaxAge was deleted: [{BaseOffset:0 EndOffset:10 Bytes:100 CreatedUnixNano:1704063600000000000 Sealed:true}]
FAIL
FAIL	github.com/nineteen1026-pixel/logspine/internal/journal	1.248s
FAIL
```

## 验证命令（pre_fix 正式取证）

```bash
go test ./internal/journal -race -count=20 -run '^TestVerifyRetentionBoundary$'
```

## pre_fix 轨迹实际执行的命令

```bash
go test ./internal/journal -race -count=20 -run '^TestVerifyRetentionBoundary$'
```

## 说明

本文档在测试模型完成当前任务后生成：现象来自真实 user_query，失败结果来自 BUG_BASE 上独立完成的 pre_fix 正式取证。做题轨迹是否执行公开复现测试不影响本文档生成；post_fix green 由 verify_result 单独记录。文档不包含根因、修复方案、正确实现或其他 Bug 的信息。
