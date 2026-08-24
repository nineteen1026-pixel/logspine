# BUG_REPRO

> Bug: bug8
> task_type: diagnosis
> answer_session_id: effb1b79-6604-4a32-b6b5-a9be6b8d2522
> pre_fix_session_id: 482ed95b-4eb0-4dbe-9cc7-2472124ff3a2

## 现象

只做定位、证据收集和根因说明，不要修改项目源码或项目测试。请调查两个 checkpoint 错误：临时写入路径被同名目录占用时，原子写操作没有生成目标文件却返回成功；checkpoint 目录本身是普通文件时，Save 第一次返回 error，但 dirty 状态被提前清掉，导致清除路径故障后的下一次保存直接变成空操作。请分别给出可重复证据和重试后果。

## 复现步骤

1. 从 `bug8_main` 初始快照准备 Go 1.22 环境。
2. 正式验证使用隔离保存的评分测试；做题模型不可读取 `_v6/`、评分测试或其他 Bug 资料。
3. 在 BUG_BASE 上执行下方正式验证命令。
4. 记录命令退出状态以及测试输出。

## 预期结果

系统应满足上文描述的公开行为契约；专项验证命令应通过并返回退出码 0，并且不应出现数据竞争报告。

## 修复前实际结果

在 BUG_BASE 上独立执行的 pre_fix 正式取证中，专项测试未通过：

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
FAIL	github.com/nineteen1026-pixel/logspine/internal/checkpoint	0.625s
FAIL
```

## 验证命令（pre_fix 正式取证）

```bash
go test ./internal/checkpoint -race -overlay /tmp/overlay.json -count=20 -run '^TestVerifyCheckpointError$'
```

## pre_fix 轨迹实际执行的命令

```bash
go test ./internal/checkpoint -race -overlay /var/folders/ct/h75_7bx50cd477c23j10n0480000gp/T//logspine-v6-bug8-pre.dvnKb4/overlay.json -count=20 -run '^TestVerifyCheckpointError$'
```

## 说明

本文档在测试模型完成当前任务后生成：现象来自真实 user_query，失败结果来自 BUG_BASE 上独立完成的 pre_fix 正式取证。做题轨迹是否执行公开复现测试不影响本文档生成；post_fix green 由 verify_result 单独记录。文档不包含根因、修复方案、正确实现或其他 Bug 的信息。
