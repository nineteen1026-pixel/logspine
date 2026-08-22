# BUG_REPRO

> Bug: bug3
> task_type: bugfix
> source_session_id: 390b0e05-f47d-46df-a7cd-ad7c80700e63

## 现象

我们有个 reader 会保留 Segment.ReadFrom(0, 2) 的结果做异步处理。同一个 segment 紧接着再调用 ReadFrom(2, 2) 后，前一份 slice 里原来 offset 0/1 的记录却变成了 offset 2/3。两次读取区间没有重叠，请修好返回值的所有权问题，并确保并发读取能力不回退。

## 复现步骤

1. 从 `bug3_main` 初始快照准备 Go 1.22 环境。
2. 由本地流程安装当前 Bug 的评分测试；测试模型不可读取 `_v6/` 或其他 Bug 资料。
3. 在项目根目录执行下方验证命令。
4. 记录命令退出状态以及测试输出。

## 预期结果

系统应满足上文描述的公开行为契约；专项验证命令应通过并返回退出码 0，并且不应出现数据竞争报告。

## 修复前实际结果

测试模型的真实做题轨迹中，专项测试未通过：

```text
=== RUN   TestVerifySegmentScan
    zz_verify_test.go:35: first result mutated after a later read: {Kind:data Offset:2 TimeUnixNano:1704067200000000000 Key:[116 119 111] Value:[118 97 108 117 101 45 116 119 111]}
--- FAIL: TestVerifySegmentScan (0.00s)
FAIL
FAIL	github.com/nineteen1026-pixel/logspine/internal/segment	0.591s
FAIL
```

## 验证命令

```bash
go test ./internal/segment -race -count=20 -run '^TestVerifySegmentScan$'
```

## 轨迹实际执行的命令

```bash
go test ./internal/segment/ -run TestVerifySegmentScan -v 2>&1 | head -40
```

> 轨迹使用了同目标包且能确认当前测试名的兼容写法；参数顺序、包路径尾部 `/`、`-v`、管道以及是否显式写出 race/count 可能不同，上面的规范命令仍以 `meta.env` 为准。

## 修复后验证

完成修复后，同一目标包的真实测试输出为：

```text
=== RUN   TestReadFromResultOwnership
--- PASS: TestReadFromResultOwnership (0.00s)
=== RUN   TestReadFromConcurrentReaders
--- PASS: TestReadFromConcurrentReaders (0.02s)
=== RUN   TestConcurrentReadDuringAppend
--- PASS: TestConcurrentReadDuringAppend (0.00s)
=== RUN   TestVerifySegmentScan
--- PASS: TestVerifySegmentScan (0.00s)
PASS
ok  	github.com/nineteen1026-pixel/logspine/internal/segment	1.638s
```

修复后实际执行的命令：

```bash
go test -race ./internal/segment/ -run 'TestReadFromResultOwnership|TestReadFromConcurrentReaders|TestVerifySegmentScan|TestConcurrentReadDuringAppend' -v 2>&1 | tail -30
```

## 说明

本文档在测试模型完成当前 Bug 后生成，内容来自该条真实 user_query 与测试轨迹。文档不包含根因、修复方案、正确实现或其他 Bug 的信息。
