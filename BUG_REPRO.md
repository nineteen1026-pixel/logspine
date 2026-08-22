# BUG_REPRO

> Bug: bug5
> task_type: bugfix
> source_session_id: fb820579-c963-485e-8d58-1b6bcadcff0e

## 现象

topic 管理层对“不存在”的表达不一致：`Manager.Stream("missing")` 返回 nil 指针，但布尔值却表示成功。另一个问题是某个 stream 第一次创建时因为目标路径被普通文件占用而失败；移除占用文件后再次创建，仍然被当成已存在，`Len` 也统计了这个从未成功建立的 stream。

请修复这两个 bug：缺失 stream 必须返回一致的未找到结果；创建失败不能留下会阻塞后续重试的状态。先不要修改代码，先执行下面的专项测试并保留修复前失败输出；完成修改后，再执行同一命令确认通过。两次原始输出都要返回，没有 red 和 green 不要结束。

## 复现步骤

1. 从 `bug5_main` 初始快照准备 Go 1.22 环境。
2. 由本地流程安装当前 Bug 的评分测试；测试模型不可读取 `_v6/` 或其他 Bug 资料。
3. 在项目根目录执行下方验证命令。
4. 记录命令退出状态以及测试输出。

## 预期结果

系统应满足上文描述的公开行为契约；专项验证命令应通过并返回退出码 0，并且不应出现数据竞争报告。

## 修复前实际结果

测试模型的真实做题轨迹中，专项测试未通过：

```text
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.02s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.02s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.02s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.03s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.03s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.02s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.03s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.03s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.02s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.02s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.02s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.03s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.03s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
--- FAIL: TestVerifyTopicNil (0.02s)
    zz_verify_test.go:21: Stream(missing) = (<nil>, true), want (nil, false)
FAIL
FAIL	github.com/nineteen1026-pixel/logspine/internal/topic	1.016s
FAIL
```

## 验证命令

```bash
go test ./internal/topic -race -count=20 -run '^TestVerifyTopicNil$'
```

## 轨迹实际执行的命令

```bash
go test ./internal/topic -race -count=20 -run '^TestVerifyTopicNil$' 2>&1
```

> 轨迹使用了同目标包且能确认当前测试名的兼容写法；参数顺序、包路径尾部 `/`、`-v`、管道以及是否显式写出 race/count 可能不同，上面的规范命令仍以 `meta.env` 为准。

## 修复后验证

完成修复后，同一目标包的真实测试输出为：

```text
ok  	github.com/nineteen1026-pixel/logspine/internal/topic	2.752s
```

修复后实际执行的命令：

```bash
go test ./internal/topic -race -count=20 -run '^TestVerifyTopicNil$' 2>&1
```

## 说明

本文档在测试模型完成当前 Bug 后生成，内容来自该条真实 user_query 与测试轨迹。文档不包含根因、修复方案、正确实现或其他 Bug 的信息。
