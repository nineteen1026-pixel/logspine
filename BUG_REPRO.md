# BUG_REPRO

> Bug: bug9
> task_type: bugfix
> source_session_id: 0c188864-dfc1-4c1d-8628-fad8787d343c

## 现象

保留策略在临界值上提前清理数据：sealed segment 恰好存活 1 小时时就被删除，但规则应该是超过 1 小时才删除；另外 journal 暴露的 segment `EndOffset` 比 `NextOffset` 少 1，使排他上界被错误地当成包含上界。

请修正这两个边界问题，确保刚好达到保留上限的数据仍保留，超过上限时的清理行为不回退，并保持 offset 区间的排他语义。改代码前先执行下面的专项测试取得 red；修复后再次执行同一命令取得 green，并返回两次原始输出。

## 复现步骤

1. 从 `bug9_main` 初始快照准备 Go 1.22 环境。
2. 由本地流程安装当前 Bug 的评分测试；测试模型不可读取 `_v6/` 或其他 Bug 资料。
3. 在项目根目录执行下方验证命令。
4. 记录命令退出状态以及测试输出。

## 预期结果

系统应满足上文描述的公开行为契约；专项验证命令应通过并返回退出码 0，并且不应出现数据竞争报告。

## 修复前实际结果

测试模型的真实做题轨迹中，专项测试未通过：

```text
    --- FAIL: TestVerifyRetentionBoundary/journal_reports_exclusive_end_offset (0.02s)
        zz_verify_test.go:27: Segments = [{BaseOffset:0 EndOffset:2 Bytes:78 CreatedUnixNano:1787390072988062000 Sealed:false}], NextOffset = 3
    --- FAIL: TestVerifyRetentionBoundary/exact_max_age_is_retained (0.00s)
        zz_verify_test.go:40: segment at exact MaxAge was deleted: [{BaseOffset:0 EndOffset:10 Bytes:100 CreatedUnixNano:1704063600000000000 Sealed:true}]
--- FAIL: TestVerifyRetentionBoundary (0.03s)
    --- FAIL: TestVerifyRetentionBoundary/journal_reports_exclusive_end_offset (0.03s)
        zz_verify_test.go:27: Segments = [{BaseOffset:0 EndOffset:2 Bytes:78 CreatedUnixNano:1787390073013124000 Sealed:false}], NextOffset = 3
    --- FAIL: TestVerifyRetentionBoundary/exact_max_age_is_retained (0.00s)
        zz_verify_test.go:40: segment at exact MaxAge was deleted: [{BaseOffset:0 EndOffset:10 Bytes:100 CreatedUnixNano:1704063600000000000 Sealed:true}]
--- FAIL: TestVerifyRetentionBoundary (0.03s)
    --- FAIL: TestVerifyRetentionBoundary/journal_reports_exclusive_end_offset (0.03s)
        zz_verify_test.go:27: Segments = [{BaseOffset:0 EndOffset:2 Bytes:78 CreatedUnixNano:1787390073042244000 Sealed:false}], NextOffset = 3
    --- FAIL: TestVerifyRetentionBoundary/exact_max_age_is_retained (0.00s)
        zz_verify_test.go:40: segment at exact MaxAge was deleted: [{BaseOffset:0 EndOffset:10 Bytes:100 CreatedUnixNano:1704063600000000000 Sealed:true}]
--- FAIL: TestVerifyRetentionBoundary (0.02s)
    --- FAIL: TestVerifyRetentionBoundary/journal_reports_exclusive_end_offset (0.02s)
        zz_verify_test.go:27: Segments = [{BaseOffset:0 EndOffset:2 Bytes:78 CreatedUnixNano:1787390073068761000 Sealed:false}], NextOffset = 3
    --- FAIL: TestVerifyRetentionBoundary/exact_max_age_is_retained (0.00s)
        zz_verify_test.go:40: segment at exact MaxAge was deleted: [{BaseOffset:0 EndOffset:10 Bytes:100 CreatedUnixNano:1704063600000000000 Sealed:true}]
--- FAIL: TestVerifyRetentionBoundary (0.02s)
    --- FAIL: TestVerifyRetentionBoundary/journal_reports_exclusive_end_offset (0.02s)
        zz_verify_test.go:27: Segments = [{BaseOffset:0 EndOffset:2 Bytes:78 CreatedUnixNano:1787390073092090000 Sealed:false}], NextOffset = 3
    --- FAIL: TestVerifyRetentionBoundary/exact_max_age_is_retained (0.00s)
        zz_verify_test.go:40: segment at exact MaxAge was deleted: [{BaseOffset:0 EndOffset:10 Bytes:100 CreatedUnixNano:1704063600000000000 Sealed:true}]
--- FAIL: TestVerifyRetentionBoundary (0.02s)
    --- FAIL: TestVerifyRetentionBoundary/journal_reports_exclusive_end_offset (0.02s)
        zz_verify_test.go:27: Segments = [{BaseOffset:0 EndOffset:2 Bytes:78 CreatedUnixNano:1787390073115650000 Sealed:false}], NextOffset = 3
    --- FAIL: TestVerifyRetentionBoundary/exact_max_age_is_retained (0.00s)
        zz_verify_test.go:40: segment at exact MaxAge was deleted: [{BaseOffset:0 EndOffset:10 Bytes:100 CreatedUnixNano:1704063600000000000 Sealed:true}]
FAIL
FAIL	github.com/nineteen1026-pixel/logspine/internal/journal	1.124s
FAIL
```

## 验证命令

```bash
go test ./internal/journal -race -count=20 -run '^TestVerifyRetentionBoundary$'
```

## 轨迹实际执行的命令

```bash
go test ./internal/journal -race -count=20 -run '^TestVerifyRetentionBoundary$' 2>&1
```

> 轨迹使用了同目标包且能确认当前测试名的兼容写法；参数顺序、包路径尾部 `/`、`-v`、管道以及是否显式写出 race/count 可能不同，上面的规范命令仍以 `meta.env` 为准。

## 修复后验证

完成修复后，同一目标包的真实测试输出为：

```text
ok  	github.com/nineteen1026-pixel/logspine/internal/journal	2.076s
```

修复后实际执行的命令：

```bash
go test ./internal/journal -race -count=20 -run '^TestVerifyRetentionBoundary$' 2>&1
```

## 说明

本文档在测试模型完成当前 Bug 后生成，内容来自该条真实 user_query 与测试轨迹。文档不包含根因、修复方案、正确实现或其他 Bug 的信息。
