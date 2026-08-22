# BUG_REPRO

> Bug: bug8
> task_type: diagnosis
> source_session_id: aa0d2350-2218-4515-91e4-55cce9b77092

## 现象

只做定位、证据收集和根因说明，不要修改代码。请调查两个 checkpoint 错误：临时写入路径被同名目录占用时，原子写操作没有生成目标文件却返回成功；checkpoint 目录本身是普通文件时，`Save` 第一次返回 error，但 dirty 状态被提前清掉，导致修复路径上的下一次保存直接变成空操作。请分别给出文件工具层和状态管理层的失败证据。以下命令必须实际执行并保留原始输出，不能只根据代码推断；执行完测试后停止，不要提出修复补丁：go test ./internal/checkpoint -race -overlay /tmp/overlay.json -count=20 -run '^TestVerifyCheckpointError$'

## 复现步骤

1. 从 `bug8_main` 初始快照准备 Go 1.22 环境。
2. 由本地流程安装当前 Bug 的评分测试；测试模型不可读取 `_v6/` 或其他 Bug 资料。
3. 在项目根目录执行下方验证命令。
4. 记录命令退出状态以及测试输出。

## 预期结果

系统应满足上文描述的公开行为契约；专项验证命令应通过并返回退出码 0，并且不应出现数据竞争报告。

## 修复前实际结果

测试模型的真实做题轨迹中，专项测试未通过：

```text
    --- FAIL: TestVerifyCheckpointError/atomic_writer_reports_repeated_open_failure (0.00s)
        zz_verify_test.go:21: WriteFileAtomic reported success without writing the file
    --- FAIL: TestVerifyCheckpointError/failed_save_stays_dirty (0.00s)
        zz_verify_test.go:39: failed Save cleared the dirty flag
--- FAIL: TestVerifyCheckpointError (0.00s)
    --- FAIL: TestVerifyCheckpointError/atomic_writer_reports_repeated_open_failure (0.00s)
        zz_verify_test.go:21: WriteFileAtomic reported success without writing the file
    --- FAIL: TestVerifyCheckpointError/failed_save_stays_dirty (0.00s)
        zz_verify_test.go:39: failed Save cleared the dirty flag
--- FAIL: TestVerifyCheckpointError (0.00s)
    --- FAIL: TestVerifyCheckpointError/atomic_writer_reports_repeated_open_failure (0.00s)
        zz_verify_test.go:21: WriteFileAtomic reported success without writing the file
    --- FAIL: TestVerifyCheckpointError/failed_save_stays_dirty (0.00s)
        zz_verify_test.go:39: failed Save cleared the dirty flag
--- FAIL: TestVerifyCheckpointError (0.00s)
    --- FAIL: TestVerifyCheckpointError/atomic_writer_reports_repeated_open_failure (0.00s)
        zz_verify_test.go:21: WriteFileAtomic reported success without writing the file
    --- FAIL: TestVerifyCheckpointError/failed_save_stays_dirty (0.00s)
        zz_verify_test.go:39: failed Save cleared the dirty flag
--- FAIL: TestVerifyCheckpointError (0.00s)
    --- FAIL: TestVerifyCheckpointError/atomic_writer_reports_repeated_open_failure (0.00s)
        zz_verify_test.go:21: WriteFileAtomic reported success without writing the file
    --- FAIL: TestVerifyCheckpointError/failed_save_stays_dirty (0.00s)
        zz_verify_test.go:39: failed Save cleared the dirty flag
--- FAIL: TestVerifyCheckpointError (0.00s)
    --- FAIL: TestVerifyCheckpointError/atomic_writer_reports_repeated_open_failure (0.00s)
        zz_verify_test.go:21: WriteFileAtomic reported success without writing the file
    --- FAIL: TestVerifyCheckpointError/failed_save_stays_dirty (0.00s)
        zz_verify_test.go:39: failed Save cleared the dirty flag
FAIL
FAIL	github.com/nineteen1026-pixel/logspine/internal/checkpoint	0.661s
FAIL
```

## 验证命令

```bash
go test ./internal/checkpoint -race -overlay /tmp/overlay.json -count=20 -run '^TestVerifyCheckpointError$'
```

## 轨迹实际执行的命令

```bash
go test ./internal/checkpoint -race -overlay /tmp/overlay.json -count=20 -run '^TestVerifyCheckpointError$' 2>&1
```

## 说明

本文档在测试模型完成当前 Bug 后生成，内容来自该条真实 user_query 与测试轨迹。文档不包含根因、修复方案、正确实现或其他 Bug 的信息。
