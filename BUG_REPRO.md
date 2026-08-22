# BUG_REPRO

> Bug: bug10
> task_type: bugfix
> source_session_id: cf99efed-3647-4683-9fb2-ee4bc48831fe

## 现象

稀疏索引的两个统计结果违反半开区间约定。检查点位于 offset 0、1、2、3 时，`CountBetween(0, 2)` 与 `CountBetween(2, 4)` 的合计变成 5，说明相邻区间重复计算了边界；当索引间隔为 10、查询长度为 30 时，`IndexDensity` 返回 4 个检查点，但期望应为 3 个。

请修正区间右边界和密度计算的临界条件，保证相邻区间不重复计数。先在基线代码上执行下面的专项测试并保留 red；完成修改后再次执行同一命令确认 green。两次测试输出都要返回，之后停止。

## 复现步骤

1. 从 `bug10_main` 初始快照准备 Go 1.22 环境。
2. 由本地流程安装当前 Bug 的评分测试；测试模型不可读取 `_v6/` 或其他 Bug 资料。
3. 在项目根目录执行下方验证命令。
4. 记录命令退出状态以及测试输出。

## 预期结果

系统应满足上文描述的公开行为契约；专项验证命令应通过并返回退出码 0，并且不应出现数据竞争报告。

## 修复前实际结果

测试模型的真实做题轨迹中，专项测试未通过：

```text
    --- FAIL: TestVerifySegindexBoundary/adjacent_ranges_do_not_double_count (0.00s)
        zz_verify_test.go:19: counts = 3 + 2, index len = 4
    --- FAIL: TestVerifySegindexBoundary/exact_interval_span_has_no_extra_checkpoint (0.00s)
        zz_verify_test.go:31: expected checkpoints = 4, want 3
--- FAIL: TestVerifySegindexBoundary (0.00s)
    --- FAIL: TestVerifySegindexBoundary/adjacent_ranges_do_not_double_count (0.00s)
        zz_verify_test.go:19: counts = 3 + 2, index len = 4
    --- FAIL: TestVerifySegindexBoundary/exact_interval_span_has_no_extra_checkpoint (0.00s)
        zz_verify_test.go:31: expected checkpoints = 4, want 3
--- FAIL: TestVerifySegindexBoundary (0.00s)
    --- FAIL: TestVerifySegindexBoundary/adjacent_ranges_do_not_double_count (0.00s)
        zz_verify_test.go:19: counts = 3 + 2, index len = 4
    --- FAIL: TestVerifySegindexBoundary/exact_interval_span_has_no_extra_checkpoint (0.00s)
        zz_verify_test.go:31: expected checkpoints = 4, want 3
--- FAIL: TestVerifySegindexBoundary (0.00s)
    --- FAIL: TestVerifySegindexBoundary/adjacent_ranges_do_not_double_count (0.00s)
        zz_verify_test.go:19: counts = 3 + 2, index len = 4
    --- FAIL: TestVerifySegindexBoundary/exact_interval_span_has_no_extra_checkpoint (0.00s)
        zz_verify_test.go:31: expected checkpoints = 4, want 3
--- FAIL: TestVerifySegindexBoundary (0.00s)
    --- FAIL: TestVerifySegindexBoundary/adjacent_ranges_do_not_double_count (0.00s)
        zz_verify_test.go:19: counts = 3 + 2, index len = 4
    --- FAIL: TestVerifySegindexBoundary/exact_interval_span_has_no_extra_checkpoint (0.00s)
        zz_verify_test.go:31: expected checkpoints = 4, want 3
--- FAIL: TestVerifySegindexBoundary (0.00s)
    --- FAIL: TestVerifySegindexBoundary/adjacent_ranges_do_not_double_count (0.00s)
        zz_verify_test.go:19: counts = 3 + 2, index len = 4
    --- FAIL: TestVerifySegindexBoundary/exact_interval_span_has_no_extra_checkpoint (0.00s)
        zz_verify_test.go:31: expected checkpoints = 4, want 3
FAIL
FAIL	github.com/nineteen1026-pixel/logspine/internal/segindex	0.594s
FAIL
```

## 验证命令

```bash
go test ./internal/segindex -race -count=20 -run '^TestVerifySegindexBoundary$'
```

## 轨迹实际执行的命令

```bash
go test ./internal/segindex -race -count=20 -run '^TestVerifySegindexBoundary$' 2>&1
```

> 轨迹使用了同目标包且能确认当前测试名的兼容写法；参数顺序、包路径尾部 `/`、`-v`、管道以及是否显式写出 race/count 可能不同，上面的规范命令仍以 `meta.env` 为准。

## 修复后验证

完成修复后，同一目标包的真实测试输出为：

```text
ok  	github.com/nineteen1026-pixel/logspine/internal/segindex	1.999s
```

修复后实际执行的命令：

```bash
go test ./internal/segindex -race -count=20 -run '^TestVerifySegindexBoundary$' 2>&1
```

## 说明

本文档在测试模型完成当前 Bug 后生成，内容来自该条真实 user_query 与测试轨迹。文档不包含根因、修复方案、正确实现或其他 Bug 的信息。
