# BUG_REPRO

> Bug: bug10
> task_type: bugfix
> answer_session_id: 998d1f7e-ce2c-425d-83f8-9d76882a6dff
> pre_fix_session_id: 7ef38cce-7f7d-47cb-900b-d3a232ae5541

## 现象

副本确认的失败路径会留下本不应存在的状态：空副本名明明被拒绝，Tracker 的数量和查询结果里却出现了一条幽灵确认；空日志收到超出日志末尾的确认时也会返回 error，但 replica 状态和 checkpoint 的 StableOffset 仍被推进。请修复失败路径的原子性，保证被拒绝的确认不改变 replica、高水位或 checkpoint，并保持后续合法确认流程不回归。请自行定位、复现和验证。

## 复现步骤

1. 从 `bug10_main` 初始快照准备 Go 1.22 环境。
2. 正式验证使用隔离保存的评分测试；做题模型不可读取 `_v6/`、评分测试或其他 Bug 资料。
3. 在 BUG_BASE 上执行下方正式验证命令。
4. 记录命令退出状态以及测试输出。

## 预期结果

系统应满足上文描述的公开行为契约；专项验证命令应通过并返回退出码 0，并且不应出现数据竞争报告。

## 修复前实际结果

在 BUG_BASE 上独立执行的 pre_fix 正式取证中，专项测试未通过：

```text
    --- FAIL: TestVerifyAckStateRollback/rejected_empty_replica_leaves_no_ghost_ack (0.00s)
        zz_verify_test.go:20: rejected Observe left 1 stored acknowledgements, want 0
    --- FAIL: TestVerifyAckStateRollback/failed_stream_ack_preserves_all_accepted_state (0.03s)
        zz_verify_test.go:49: failed ObserveAck changed checkpoint from {StableOffset:0 SegmentBase:0 UpdatedUnixNano:0} to {StableOffset:1 SegmentBase:0 UpdatedUnixNano:1704067200000000000}
--- FAIL: TestVerifyAckStateRollback (0.04s)
    --- FAIL: TestVerifyAckStateRollback/rejected_empty_replica_leaves_no_ghost_ack (0.00s)
        zz_verify_test.go:20: rejected Observe left 1 stored acknowledgements, want 0
    --- FAIL: TestVerifyAckStateRollback/failed_stream_ack_preserves_all_accepted_state (0.04s)
        zz_verify_test.go:49: failed ObserveAck changed checkpoint from {StableOffset:0 SegmentBase:0 UpdatedUnixNano:0} to {StableOffset:1 SegmentBase:0 UpdatedUnixNano:1704067200000000000}
--- FAIL: TestVerifyAckStateRollback (0.04s)
    --- FAIL: TestVerifyAckStateRollback/rejected_empty_replica_leaves_no_ghost_ack (0.00s)
        zz_verify_test.go:20: rejected Observe left 1 stored acknowledgements, want 0
    --- FAIL: TestVerifyAckStateRollback/failed_stream_ack_preserves_all_accepted_state (0.04s)
        zz_verify_test.go:49: failed ObserveAck changed checkpoint from {StableOffset:0 SegmentBase:0 UpdatedUnixNano:0} to {StableOffset:1 SegmentBase:0 UpdatedUnixNano:1704067200000000000}
--- FAIL: TestVerifyAckStateRollback (0.03s)
    --- FAIL: TestVerifyAckStateRollback/rejected_empty_replica_leaves_no_ghost_ack (0.00s)
        zz_verify_test.go:20: rejected Observe left 1 stored acknowledgements, want 0
    --- FAIL: TestVerifyAckStateRollback/failed_stream_ack_preserves_all_accepted_state (0.03s)
        zz_verify_test.go:49: failed ObserveAck changed checkpoint from {StableOffset:0 SegmentBase:0 UpdatedUnixNano:0} to {StableOffset:1 SegmentBase:0 UpdatedUnixNano:1704067200000000000}
--- FAIL: TestVerifyAckStateRollback (0.05s)
    --- FAIL: TestVerifyAckStateRollback/rejected_empty_replica_leaves_no_ghost_ack (0.00s)
        zz_verify_test.go:20: rejected Observe left 1 stored acknowledgements, want 0
    --- FAIL: TestVerifyAckStateRollback/failed_stream_ack_preserves_all_accepted_state (0.05s)
        zz_verify_test.go:49: failed ObserveAck changed checkpoint from {StableOffset:0 SegmentBase:0 UpdatedUnixNano:0} to {StableOffset:1 SegmentBase:0 UpdatedUnixNano:1704067200000000000}
--- FAIL: TestVerifyAckStateRollback (0.04s)
    --- FAIL: TestVerifyAckStateRollback/rejected_empty_replica_leaves_no_ghost_ack (0.00s)
        zz_verify_test.go:20: rejected Observe left 1 stored acknowledgements, want 0
    --- FAIL: TestVerifyAckStateRollback/failed_stream_ack_preserves_all_accepted_state (0.04s)
        zz_verify_test.go:49: failed ObserveAck changed checkpoint from {StableOffset:0 SegmentBase:0 UpdatedUnixNano:0} to {StableOffset:1 SegmentBase:0 UpdatedUnixNano:1704067200000000000}
FAIL
FAIL	github.com/nineteen1026-pixel/logspine/internal/topic	1.508s
FAIL
```

## 验证命令（pre_fix 正式取证）

```bash
go test ./internal/topic -race -count=20 -run '^TestVerifyAckStateRollback$'
```

## pre_fix 轨迹实际执行的命令

```bash
go test ./internal/topic -race -count=20 -run '^TestVerifyAckStateRollback$'
```

## 说明

本文档在测试模型完成当前任务后生成：现象来自真实 user_query，失败结果来自 BUG_BASE 上独立完成的 pre_fix 正式取证。做题轨迹是否执行公开复现测试不影响本文档生成；post_fix green 由 verify_result 单独记录。文档不包含根因、修复方案、正确实现或其他 Bug 的信息。
