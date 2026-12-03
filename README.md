# batch57-go-game-av-08

## 题面

字幕轨在整体偏移后出现了条目压到下一句、同轨同时显示过多、相邻同文没有合并的情况：短条目驻留不到按字数换算的最短时长，偏移后的条目还跨过了断点，播放器按 tick 查询时同一 tick 返回的顺序每次都不一样。

范围：模块 gsb/batch57-go-game-av-08，文件 subtitle_cue_timeline.go，包名 task，核心类型 SubtitleCueTimeline。时间单位是逻辑 tick，由调用方给定，测试不读系统时钟。

公开接口：
NewSubtitleCueTimeline(cfg TimelineConfig) *SubtitleCueTimeline
Config() TimelineConfig
Limits() Limits
AddCue(cueID string, track int, start, end uint64, priority int, text string) (Cue, error)
SetOffset(offset int64) error
SetBreakpoints(points []uint64) error
SetLimits(limits Limits) error
Resolve() ([]ResolvedCue, error)
Publish() ([]ResolvedCue, error)
AtTick(tick uint64) ([]ResolvedCue, error)
Explain(cueID string) (Decision, bool)
CueOf(cueID string) (Cue, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. AddCue 的轨道必须在 0 到 MaxTracks 减一之间，否则返回 ErrInvalidTrack；结束 tick 小于起始 tick 或标识为空返回 ErrInvalidCue；重复标识返回 ErrCueExists；零长度条目允许登记。
2. 最短驻留按文本字数乘 TicksPerChar 计算，并且不低于 MinDwellTicks；结算后不足的条目延长到要求值。
3. SetOffset 只接受非负值，否则返回 ErrInvalidOffset；偏移在结算时统一加到起止 tick 上。
4. 同一轨道上文本相同且首尾相接的两条条目先合并为一条，后者状态记为 merged 并指向被并入的条目。
5. 偏移后条目跨越断点时按断点切开，切出的后续片段标识为原标识加井号与序号；切分后每段仍按最短驻留检查。
6. 同轨条目按起始 tick 升序、优先级降序、标识升序处理；同轨同时显示的条目数不得超过 MaxPerTrack，达到上限时整条后移到同轨最早结束的条目之后再判定。
7. 在同时显示数未达上限时，新条目可以截断优先级更低的已排条目；截断后不足最短驻留的条目整条丢弃，原因记为 min_dwell。
8. 同轨已有上限条数时，新条目即使优先级更高也要等前一条结束后再显示；起止 tick 完全相同的两条按优先级裁决，优先级相同按标识升序。
9. 因超出同轨上限而无法放置的条目整条丢弃并把原因记为 track_limit；被推到结束之后的条目记为 pushed_past_end。
10. Resolve 返回按起始 tick、轨道、标识排序的可见片段，同一输入重复结算得到同一结果；结算后每条条目状态为 scheduled、merged 或 dropped。
11. Publish 冻结时间轴并返回可见片段，重复发布返回同一结果；发布后再登记、改偏移、改断点或改上限都返回 ErrPublished。
12. AtTick 只在发布后可用，未发布返回 ErrNotPublished；返回覆盖该 tick 的片段，按轨道、起始 tick、标识升序排列；Explain 与 CueOf 只读，未知标识返回 false。

硬约束：
- 确定性：同一 tick 的查询结果与结算结果只由输入决定，重复调用完全一致。
- 上限与预算：同轨同时显示条数、轨道取值范围、最短驻留都是硬性约束，超限只影响本次条目。
- 快照与恢复：Snapshot 保存条目、偏移、断点、上限与已发布结果；Restore 必须拒绝轨道越界或标识重复的数据，损坏输入返回 ErrBadSnapshot 且原状态不变。

验收：交回可运行的 go test ./...，覆盖重叠消解、最短驻留、断点切分、同文合并、发布冻结、按 tick 查询与快照恢复；测试不得改动，也不得按固定标识预先写死输出。

## 运行方式

```
cd batch57-go-game-av-08
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch57-go-game-av-08`
- 包名：`task`
- 实现文件：`subtitle_cue_timeline.go`
- 测试文件：`tests/test_subtitle_cue_timeline_test.go`
