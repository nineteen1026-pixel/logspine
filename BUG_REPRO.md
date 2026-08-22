# BUG_REPRO

> Bug: bug7
> task_type: bugfix
> source_session_id: ea19a2ec-b4af-401a-8e10-a9c39b39b30a

## 现象

服务启动恢复时，日志中间的一个 segment 无法读取，单 stream 恢复仍然报告成功；配置包含多个 stream 时，其中一个 stream 的路径是普通文件，整体恢复也继续运行。这样服务会带着不完整的日志状态启动。请修复恢复流程的错误传播：任意 segment 恢复失败，或任意 stream 恢复失败，都必须让上层收到 error，同时保持正常日志恢复路径不变。修改完成后必须运行下面的回归测试并返回完整结果，再结束本次任务：go test ./internal/server -race -count=20 -run '^TestVerifyRecoveryError$'

## 复现步骤

1. 从 `bug7_main` 初始快照准备 Go 1.22 环境。
2. 由本地流程安装当前 Bug 的评分测试；测试模型不可读取 `_v6/` 或其他 Bug 资料。
3. 在项目根目录执行下方验证命令。
4. 记录命令退出状态以及测试输出。

## 预期结果

系统应满足上文描述的公开行为契约；专项验证命令应通过并返回退出码 0，并且不应出现数据竞争报告。

## 修复前实际结果

测试模型的真实做题轨迹中，专项测试未通过：

```text
--- FAIL: TestVerifyRecoveryError (0.02s)
    --- FAIL: TestVerifyRecoveryError/unreadable_segment_fails_recovery (0.02s)
        zz_verify_test.go:44: recovery.Run ignored an unreadable segment
    --- FAIL: TestVerifyRecoveryError/unreadable_stream_fails_server_recovery (0.00s)
        zz_verify_test.go:61: recoverStreams ignored an unreadable stream directory
FAIL
FAIL	github.com/nineteen1026-pixel/logspine/internal/server	0.484s
FAIL
```

## 验证命令

```bash
go test ./internal/server -race -count=20 -run '^TestVerifyRecoveryError$'
```

## 轨迹实际执行的命令

```bash
go test ./internal/server -run '^TestVerifyRecoveryError$' -count=1 2>&1 | head -40
```

> 轨迹使用了同目标包且能确认当前测试名的兼容写法；参数顺序、包路径尾部 `/`、`-v`、管道以及是否显式写出 race/count 可能不同，上面的规范命令仍以 `meta.env` 为准。

## 修复后验证

完成修复后，同一目标包的真实测试输出为：

```text
=== RUN   TestVerifyRecoveryError
=== RUN   TestVerifyRecoveryError/unreadable_segment_fails_recovery
=== RUN   TestVerifyRecoveryError/unreadable_stream_fails_server_recovery
--- PASS: TestVerifyRecoveryError (0.00s)
    --- PASS: TestVerifyRecoveryError/unreadable_segment_fails_recovery (0.00s)
    --- PASS: TestVerifyRecoveryError/unreadable_stream_fails_server_recovery (0.00s)
=== RUN   TestVerifyRecoveryError
=== RUN   TestVerifyRecoveryError/unreadable_segment_fails_recovery
=== RUN   TestVerifyRecoveryError/unreadable_stream_fails_server_recovery
--- PASS: TestVerifyRecoveryError (0.00s)
    --- PASS: TestVerifyRecoveryError/unreadable_segment_fails_recovery (0.00s)
    --- PASS: TestVerifyRecoveryError/unreadable_stream_fails_server_recovery (0.00s)
=== RUN   TestVerifyRecoveryError
=== RUN   TestVerifyRecoveryError/unreadable_segment_fails_recovery
=== RUN   TestVerifyRecoveryError/unreadable_stream_fails_server_recovery
--- PASS: TestVerifyRecoveryError (0.00s)
    --- PASS: TestVerifyRecoveryError/unreadable_segment_fails_recovery (0.00s)
    --- PASS: TestVerifyRecoveryError/unreadable_stream_fails_server_recovery (0.00s)
=== RUN   TestVerifyRecoveryError
=== RUN   TestVerifyRecoveryError/unreadable_segment_fails_recovery
=== RUN   TestVerifyRecoveryError/unreadable_stream_fails_server_recovery
--- PASS: TestVerifyRecoveryError (0.00s)
    --- PASS: TestVerifyRecoveryError/unreadable_segment_fails_recovery (0.00s)
    --- PASS: TestVerifyRecoveryError/unreadable_stream_fails_server_recovery (0.00s)
=== RUN   TestVerifyRecoveryError
=== RUN   TestVerifyRecoveryError/unreadable_segment_fails_recovery
=== RUN   TestVerifyRecoveryError/unreadable_stream_fails_server_recovery
--- PASS: TestVerifyRecoveryError (0.00s)
    --- PASS: TestVerifyRecoveryError/unreadable_segment_fails_recovery (0.00s)
    --- PASS: TestVerifyRecoveryError/unreadable_stream_fails_server_recovery (0.00s)
PASS
ok  	github.com/nineteen1026-pixel/logspine/internal/server	1.698s
```

修复后实际执行的命令：

```bash
go test ./internal/server -race -count=20 -run '^TestVerifyRecoveryError$' -v 2>&1
```

## 说明

本文档在测试模型完成当前 Bug 后生成，内容来自该条真实 user_query 与测试轨迹。文档不包含根因、修复方案、正确实现或其他 Bug 的信息。
