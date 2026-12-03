# 判定复算对照表

对照场景配置：`WindowTicks=10`、`DefaultLimit=2`、`MaxSubjects=4`、`MaxRecords=20`、`MaxRevisions=3`。所有窗口均由 `tick / WindowTicks` 向下取整得到，边界时刻归入新窗口。

## 修订表

| 修订序号 | 修订 ID | 上限 | 生效窗口 |
|---:|---|---:|---|
| 0 | `rev-default` | 2 | 窗口 0 |
| 1 | `rev-2` | 5 | 窗口 1 |
| 2 | `rev-3` | 1 | 窗口 3 |

## 窗口汇总

| 窗口序号 | 钉扎修订 | 上限 | 用量 | 判定数 | 放行 | 拒绝 | 封存 |
|---:|---|---:|---|---:|---:|---:|---|
| 0 | `rev-default` | 2 | `alice=2, bob=1` | 4 | 3 | 1 | 是 |
| 1 | `rev-2` | 5 | `alice=5, bob=1` | 7 | 6 | 1 | 是 |
| 2 | - | - | - | - | - | - | 未建档 |
| 3 | `rev-3` | 1 | `alice=1` | 2 | 1 | 1 | 是 |

窗口 2 在 tick 20–29 区间没有请求，因此不建档；窗口 3 由 tick 30 首次打开。

## 逐条判定与复算

复算公式：`replayedAllowed = usedBefore < limit`；`consistent = replayedAllowed == recordedAllowed`。一致时 `Explain.Cause` 为空。

| 窗口 | 钉扎修订 | 上限 | 序号 | 主体 | Tick | usedBefore | usedAfter | 原判定 | 复算判定 | 一致 | Cause |
|---:|---|---:|---:|---|---:|---:|---:|---|---|---|---|
| 0 | `rev-default` | 2 | 1 | alice | 1 | 0 | 1 | 放行 | 放行 | 是 | 空 |
| 0 | `rev-default` | 2 | 2 | alice | 2 | 1 | 2 | 放行 | 放行 | 是 | 空 |
| 0 | `rev-default` | 2 | 3 | alice | 3 | 2 | 2 | 拒绝 | 拒绝 | 是 | 空 |
| 0 | `rev-default` | 2 | 4 | bob | 4 | 0 | 1 | 放行 | 放行 | 是 | 空 |
| 1 | `rev-2` | 5 | 5 | alice | 10 | 0 | 1 | 放行 | 放行 | 是 | 空 |
| 1 | `rev-2` | 5 | 6 | bob | 11 | 0 | 1 | 放行 | 放行 | 是 | 空 |
| 1 | `rev-2` | 5 | 7 | alice | 12 | 1 | 2 | 放行 | 放行 | 是 | 空 |
| 1 | `rev-2` | 5 | 8 | alice | 13 | 2 | 3 | 放行 | 放行 | 是 | 空 |
| 1 | `rev-2` | 5 | 9 | alice | 14 | 3 | 4 | 放行 | 放行 | 是 | 空 |
| 1 | `rev-2` | 5 | 10 | alice | 15 | 4 | 5 | 放行 | 放行 | 是 | 空 |
| 1 | `rev-2` | 5 | 11 | alice | 16 | 5 | 5 | 拒绝 | 拒绝 | 是 | 空 |
| 3 | `rev-3` | 1 | 12 | alice | 30 | 0 | 1 | 放行 | 放行 | 是 | 空 |
| 3 | `rev-3` | 1 | 13 | alice | 31 | 1 | 1 | 拒绝 | 拒绝 | 是 | 空 |

同一主体 alice 在窗口 0 因 `usedBefore=2, limit=2` 被拒绝，在紧邻的窗口 1 因钉扎了 `rev-2, limit=5` 且 `usedBefore=0` 被放行。两个结论均可用各自窗口的修订复算还原，不会因切换当前修订而翻案。

## 封存窗口拒绝追加

以下请求均未写入判定、未消耗序号，窗口用量保持不变：

| 尝试窗口 | 钉扎修订 | 上限 | 追加时窗口用量 | 追加 Tick | 新记录序号 | 结果 |
|---:|---|---:|---|---:|---|---|
| 0 | `rev-default` | 2 | `alice=2, bob=1` | 3 | 未生成 | `ErrWindowSealed`（窗口 1 打开时自动封存） |
| 1 | `rev-2` | 5 | `alice=5, bob=1` | 11 | 未生成 | `ErrWindowSealed`（显式 `SealWindow` 后） |
| 3 | `rev-3` | 1 | `alice=1` | 31 | 未生成 | `ErrWindowSealed`（显式 `SealWindow` 后） |

快照恢复后窗口 0、1、3 仍为封存状态；再次向窗口 0 的 tick 3、窗口 1 的 tick 11、窗口 3 的 tick 31 追加，均继续返回 `ErrWindowSealed`。
