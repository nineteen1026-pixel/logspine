# BUG_REPRO

> Bug: bug4
> task_type: diagnosis
> answer_session_id: 23a8b496-b027-417c-8f08-3fdb90366f46
> pre_fix_session_id: 11265393-650a-4fd7-97a2-50ffa5369f0e

## 现象

请只做定位和证据收集，不要修改项目源码或项目测试。压缩快照有两种污染：修改 compact.Run 返回的未过期 tombstone key 时，输入记录也被一起改了；另外对 CompactAll 中 stream A 的 slice 追加一条记录，stream B 原有的第一条记录会被覆盖。请分别说明两种返回值所有权如何被破坏，并给出可重复证据。先不要修改任何项目文件或业务代码。请先在 /tmp 中创建临时外部测试，并通过 go test -overlay 复现问题；禁止在项目目录写入测试文件。看到真实失败后清理临时文件，再给出具体文件、函数、机制和证据。

## 复现步骤

1. 从 `bug4_main` 初始快照准备 Go 1.22 环境。
2. 正式验证使用隔离保存的评分测试；做题模型不可读取 `_v6/`、评分测试或其他 Bug 资料。
3. 在 BUG_BASE 上执行下方正式验证命令。
4. 记录命令退出状态以及测试输出。

## 预期结果

系统应满足上文描述的公开行为契约；专项验证命令应通过并返回退出码 0，并且不应出现数据竞争报告。

## 修复前实际结果

在 BUG_BASE 上独立执行的 pre_fix 正式取证中，专项测试未通过：

```text
    --- FAIL: TestVerifyCompactSlice/kept_tombstone_is_cloned (0.00s)
        zz_verify_test.go:27: compacted tombstone aliases the caller input
    --- FAIL: TestVerifyCompactSlice/stream_windows_do_not_alias (0.06s)
        zz_verify_test.go:53: appending to stream a overwrote stream b: {Kind:invalid Offset:0 TimeUnixNano:0 Key:[101 120 116 114 97] Value:[]}
--- FAIL: TestVerifyCompactSlice (0.07s)
    --- FAIL: TestVerifyCompactSlice/kept_tombstone_is_cloned (0.00s)
        zz_verify_test.go:27: compacted tombstone aliases the caller input
    --- FAIL: TestVerifyCompactSlice/stream_windows_do_not_alias (0.06s)
        zz_verify_test.go:53: appending to stream a overwrote stream b: {Kind:invalid Offset:0 TimeUnixNano:0 Key:[101 120 116 114 97] Value:[]}
--- FAIL: TestVerifyCompactSlice (0.07s)
    --- FAIL: TestVerifyCompactSlice/kept_tombstone_is_cloned (0.00s)
        zz_verify_test.go:27: compacted tombstone aliases the caller input
    --- FAIL: TestVerifyCompactSlice/stream_windows_do_not_alias (0.07s)
        zz_verify_test.go:53: appending to stream a overwrote stream b: {Kind:invalid Offset:0 TimeUnixNano:0 Key:[101 120 116 114 97] Value:[]}
--- FAIL: TestVerifyCompactSlice (0.08s)
    --- FAIL: TestVerifyCompactSlice/kept_tombstone_is_cloned (0.00s)
        zz_verify_test.go:27: compacted tombstone aliases the caller input
    --- FAIL: TestVerifyCompactSlice/stream_windows_do_not_alias (0.08s)
        zz_verify_test.go:53: appending to stream a overwrote stream b: {Kind:invalid Offset:0 TimeUnixNano:0 Key:[101 120 116 114 97] Value:[]}
--- FAIL: TestVerifyCompactSlice (0.07s)
    --- FAIL: TestVerifyCompactSlice/kept_tombstone_is_cloned (0.00s)
        zz_verify_test.go:27: compacted tombstone aliases the caller input
    --- FAIL: TestVerifyCompactSlice/stream_windows_do_not_alias (0.07s)
        zz_verify_test.go:53: appending to stream a overwrote stream b: {Kind:invalid Offset:0 TimeUnixNano:0 Key:[101 120 116 114 97] Value:[]}
--- FAIL: TestVerifyCompactSlice (0.06s)
    --- FAIL: TestVerifyCompactSlice/kept_tombstone_is_cloned (0.00s)
        zz_verify_test.go:27: compacted tombstone aliases the caller input
    --- FAIL: TestVerifyCompactSlice/stream_windows_do_not_alias (0.06s)
        zz_verify_test.go:53: appending to stream a overwrote stream b: {Kind:invalid Offset:0 TimeUnixNano:0 Key:[101 120 116 114 97] Value:[]}
FAIL
FAIL	github.com/nineteen1026-pixel/logspine/internal/compact	1.946s
FAIL
```

## 验证命令（pre_fix 正式取证）

```bash
go test ./internal/compact -race -overlay /tmp/overlay.json -count=20 -run '^TestVerifyCompactSlice$'
```

## pre_fix 轨迹实际执行的命令

```bash
go test ./internal/compact -race -overlay /var/folders/ct/h75_7bx50cd477c23j10n0480000gp/T//logspine-v6-bug4-pre.NnVNt0/overlay.json -count=20 -run '^TestVerifyCompactSlice$'
```

## 说明

本文档在测试模型完成当前任务后生成：现象来自真实 user_query，失败结果来自 BUG_BASE 上独立完成的 pre_fix 正式取证。做题轨迹是否执行公开复现测试不影响本文档生成；post_fix green 由 verify_result 单独记录。文档不包含根因、修复方案、正确实现或其他 Bug 的信息。
