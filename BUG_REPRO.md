# BUG_REPRO

> Bug: bug5
> task_type: bugfix
> answer_session_id: 2c595a7d-186f-420f-9ef3-a58972549226
> pre_fix_session_id: d7e636e2-1008-41fb-9636-81d998fbc2c3

## 现象

topic 管理层对“不存在”的表达不一致：Manager.Stream("missing") 返回 nil 指针，但布尔值却表示成功。另一个问题是某个 stream 第一次 Create 因目标路径被普通文件占用而失败；移除占用文件后再次创建，仍然被当成已存在，Len 也统计了这个从未成功建立的 stream。请统一缺失 stream 的返回契约，并保证创建失败不残留状态，清除路径故障后可以正常重试。修改实现前，先依据公开接口建立最小失败复现并实际运行；确认失败后再修复。完成后运行相关包测试和完整公开测试。最后只汇报根因、修改文件和实际测试结果。

## 复现步骤

1. 从 `bug5_main` 初始快照准备 Go 1.22 环境。
2. 正式验证使用隔离保存的评分测试；做题模型不可读取 `_v6/`、评分测试或其他 Bug 资料。
3. 在 BUG_BASE 上执行下方正式验证命令。
4. 记录命令退出状态以及测试输出。

## 预期结果

系统应满足上文描述的公开行为契约；专项验证命令应通过并返回退出码 0，并且不应出现数据竞争报告。

## 修复前实际结果

在 BUG_BASE 上独立执行的 pre_fix 正式取证中，专项测试未通过：

```text
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.02s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.02s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.03s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.03s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.03s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.03s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.04s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.04s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.03s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.04s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.05s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.05s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.02s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.04s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
FAIL
FAIL	github.com/nineteen1026-pixel/logspine/internal/topic	1.185s
FAIL
```

## 验证命令（pre_fix 正式取证）

```bash
go test ./internal/topic -race -count=20 -run '^TestVerifyTopicNil$'
```

## pre_fix 轨迹实际执行的命令

```bash
go test ./internal/topic -race -count=20 -run '^TestVerifyTopicNil$'
```

## 说明

本文档在测试模型完成当前任务后生成：现象来自真实 user_query，失败结果来自 BUG_BASE 上独立完成的 pre_fix 正式取证。做题轨迹是否执行公开复现测试不影响本文档生成；post_fix green 由 verify_result 单独记录。文档不包含根因、修复方案、正确实现或其他 Bug 的信息。
