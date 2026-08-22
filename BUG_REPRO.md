# BUG_REPRO

> Bug: bug1
> task_type: bugfix
> source_session_id: 8b44add5-e53a-4051-94b3-69fd0dc9f1d7

## 现象

日志写入压测的刷盘指标和策略完全对不上：我们设的是累积 4 条记录自动刷一次，40 条并发 append 结束后理论上应该接近 10 次，实际 journal.syncs 经常超过 30。串行低速写时没有这么明显。请排查自动刷盘的并发协调和待刷盘计数，修好后不能破坏显式 Sync 与其他 journal 测试。

## 复现步骤

1. 从 `bug1_main` 初始快照准备 Go 1.22 环境。
2. 由本地流程安装当前 Bug 的评分测试；测试模型不可读取 `_v6/` 或其他 Bug 资料。
3. 在项目根目录执行下方验证命令。
4. 记录命令退出状态以及测试输出。

## 预期结果

系统应满足上文描述的公开行为契约；专项验证命令应通过并返回退出码 0，并且不应出现数据竞争报告。

## 修复前实际结果

测试模型的真实做题轨迹中，专项测试未通过：

```text
--- FAIL: TestVerifyConcurrentAppendFlushCount (0.55s)
    zz_verify_test.go:63: journal.syncs = 37, want <= 12 (total=40, threshold=4) — records counter never got reset
FAIL
FAIL	github.com/nineteen1026-pixel/logspine/internal/journal	2.178s
ok  	github.com/nineteen1026-pixel/logspine/internal/flush	0.983s
FAIL
```

## 验证命令

```bash
go test ./internal/journal -race -count=20 -run '^TestVerifyConcurrentAppendFlushCount$'
```

## 轨迹实际执行的命令

```bash
go test ./internal/journal/... ./internal/flush/... 2>&1 | tail -40
```

> 轨迹使用了同目标包且能确认当前测试名的兼容写法；参数顺序、包路径尾部 `/`、`-v`、管道以及是否显式写出 race/count 可能不同，上面的规范命令仍以 `meta.env` 为准。

## 修复后验证

完成修复后，同一目标包的真实测试输出为：

```text
=== RUN   TestVerifyConcurrentAppendFlushCount
--- PASS: TestVerifyConcurrentAppendFlushCount (0.15s)
PASS
ok  	github.com/nineteen1026-pixel/logspine/internal/journal	0.518s
```

修复后实际执行的命令：

```bash
go test ./internal/journal/ -run 'TestVerifyConcurrentAppendFlushCount$' -v 2>&1 | tail -6
```

## 说明

本文档在测试模型完成当前 Bug 后生成，内容来自该条真实 user_query 与测试轨迹。文档不包含根因、修复方案、正确实现或其他 Bug 的信息。
