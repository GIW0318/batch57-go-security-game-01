# batch57-go-game-dev-19 / buff_stack_arbiter

模块路径：`gsb/batch57-go-game-dev-19`
包名：`task`
实现文件：`buff_stack_arbiter.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-19` 导入实现）

## 题面

一名玩家连续吃到同一来源的同一个增益，层数被叠成两层，剩余 tick 反而缩短；换来源追加时层序被打乱，到期移除先删掉了后上的层；驱散一次越过了层数上限；跨帧比较时同一份层表给出两种剩余 tick。请在模块 gsb/batch57-go-game-dev-19 的文件 buff_stack_arbiter.go 中实现包名 task、核心类型 BuffStackArbiter 的增益层仲裁。

公开入口：
NewBuffStackArbiter(cfg BuffConfig) (*BuffStackArbiter, error)
Config() BuffConfig
RegisterTarget(targetID string) (TargetState, error)
TargetStateOf(targetID string) (TargetState, bool)
ApplyBuff(targetID, sourceID, buffID string, durationTicks int, tick int64) (LayerRecord, error)
RefreshSameSource(targetID, sourceID, buffID string, durationTicks int, tick int64) (LayerRecord, error)
StackForeign(targetID, sourceID, buffID string, durationTicks int, tick int64) (LayerRecord, error)
ExpireTick(targetID string, tick int64) (ExpireResult, error)
Dispel(targetID string, count int, tick int64) (DispelResult, error)
LayerView(targetID string) []LayerRecord
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置给出目标上限、每目标层数上限与持续时间区间；任一缺失、为零或区间倒置返回 ErrInvalidConfig。
2. 目标标识不得为空白，新目标层表为空；重复返回 ErrTargetExists，数量到顶返回 ErrTargetLimit。
3. 施加增益时来源与增益标识都不得为空，持续时间必须落在区间内，tick 为逻辑帧号且不得为负也不得小于该目标上次推进的 tick，否则分别返回 ErrInvalidSource、ErrInvalidBuff、ErrDurationRange、ErrInvalidTick、ErrTickRegress。
4. 同一目标的同一来源同一增益只保留一层，再次施加是刷新而不是叠层：层序不变，剩余 tick 取刷新前剩余与新持续时间的较大者，到期 tick 随之前移或保持。
5. 不同来源各自占一层，新层追加到末尾，层序从 1 连续编号，刷新不改变层序；层数达到上限后新来源返回 ErrLayerLimit，已有来源的刷新不受上限影响。
6. 同源刷新入口只接受已存在的来源与增益组合，缺失返回 ErrSourceNotFound；异源叠层入口只接受尚未出现的组合，重复返回 ErrDuplicateSource，达到上限返回 ErrLayerLimit。
7. 到期按 tick 推进：所有到期 tick 不大于当前 tick 的层按到期 tick 从早到晚移除，同一到期 tick 按层序从前往后，剩余层的层序重新连续编号，返回被移除层的顺序与剩余层数，同一层只移除一次。
8. 未到期的层在推进后剩余 tick 等于到期 tick 减当前 tick；没有层到期时推进仍然成功，返回空移除列表与完整剩余层数。
9. 驱散按层序从最后一层向前移除，数量超过现存层数时移除全部并如实返回实际数量，数量非正返回 ErrInvalidCount。
10. 同源刷新时若旧剩余大于新持续时间，剩余与到期 tick 都保持旧值；驱散发生在某些层正好到期的同一 tick 时，先按到期移除再驱散剩余层。
11. 快照保存目标、层表、层序与上次推进 tick；恢复后层表与剩余 tick 一致，上次推进 tick 决定后续拒绝边界，早于它的操作返回 ErrTickRegress，损坏负载返回 ErrBadSnapshot 且现有内容不变。
12. 同一目标上的施加、刷新、到期与驱散在同一临界区内串行完成，层序与移除顺序由逻辑 tick 和到达顺序唯一确定，不读系统时钟，并发施加不产生重复层。

硬约束：同源只刷新不叠层；总层数不得超过上限；到期与驱散严格按层序；所有推进只用逻辑 tick；层表是唯一事实来源。交付时给出一次到期与一次驱散前后的层表快照，逐层列出层序、来源、剩余 tick 与到期 tick，并说明被移除的层为何是这些层，层序编号跨帧一致。

## 运行方式

```bash
go test ./...
```
