# BUG_REPRO

> Bug: bug4
> task_type: diagnosis
> source_session_id: 68ce9b77-9994-4254-ad0c-15fdcd1a81fb

## 现象

请先只做定位和证据收集，不要修改代码。压缩快照有两种污染：修改 compact.Run 返回的未过期 tombstone key 时，输入记录也被一起改了；另外对 CompactAll 中 stream A 的 slice 追加一条记录，stream B 原有的第一条记录会被覆盖。需要明确哪两段切片处理各自违反了什么所有权边界。只执行下面的测试命令并保留原始输出，不要修改任何文件，不要执行额外命令：go test ./internal/compact -race -overlay /tmp/overlay.json -count=20 -run '^TestVerifyCompactSlice$'

## 复现步骤

1. 从 `bug4_main` 初始快照准备 Go 1.22 环境。
2. 由本地流程安装当前 Bug 的评分测试；测试模型不可读取 `_v6/` 或其他 Bug 资料。
3. 在项目根目录执行下方验证命令。
4. 记录命令退出状态以及测试输出。

## 预期结果

系统应满足上文描述的公开行为契约；专项验证命令应通过并返回退出码 0，并且不应出现数据竞争报告。

## 修复前实际结果

测试模型的真实做题轨迹中，专项测试未通过：

```text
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
--- FAIL: TestVerifyCompactSlice (0.06s)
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
FAIL
FAIL	github.com/nineteen1026-pixel/logspine/internal/compact	2.146s
FAIL
```

## 验证命令

```bash
go test ./internal/compact -race -overlay /tmp/overlay.json -count=20 -run '^TestVerifyCompactSlice$'
```

## 轨迹实际执行的命令

```bash
go test ./internal/compact -race -overlay /tmp/overlay.json -count=20 -run '^TestVerifyCompactSlice$'
```

## 说明

本文档在测试模型完成当前 Bug 后生成，内容来自该条真实 user_query 与测试轨迹。文档不包含根因、修复方案、正确实现或其他 Bug 的信息。
