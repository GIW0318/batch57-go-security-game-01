# batch57-go-game-dev-11 / quest_objective_credit

模块路径：`gsb/batch57-go-game-dev-11`
包名：`task`
实现文件：`quest_objective_credit.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-11` 导入实现）

## 题面

一次范围击杀事件被广播给三条任务目标后，三条目标的计数同时跳到各自上限，其中两条本应只记到上限为止；更奇怪的是，已经冻结的旧目标在事件再次到达时继续上涨，提交后的任务也还能加数。排查发现，计数按整条事件累加，超出部分被写进了下一次事件，冻结只改了显示状态。请在模块 gsb/batch57-go-game-dev-11 的文件 quest_objective_credit.go 里实现包名 task、核心类型 QuestObjectiveCredit 的任务目标计数。每个目标维护独立计数与上限，事件可以同时记给多个目标，但每个目标只取上限内的增量。

关键方法签名：
NewQuestObjectiveCredit(cfg CreditConfig) *QuestObjectiveCredit
Config() CreditConfig
RegisterQuest(questID string) error
RegisterObjective(objectiveID, questID string, cap int64) (ObjectiveState, error)
ReplaceObjective(questID, oldObjectiveID, newObjectiveID string, cap int64) (ObjectiveState, error)
FreezeObjective(objectiveID string, frame uint64) (ObjectiveState, error)
Credit(eventID string, frame uint64, objectiveIDs []string, amount int64) ([]CreditResult, error)
DedupeKey(eventID, objectiveID string) string
CapOf(objectiveID string) (int64, bool)
ProgressOf(objectiveID string) (ObjectiveState, bool)
ObjectivesOf(questID string) []ObjectiveState
SubmitQuest(questID string) (QuestProgress, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 任务标识非空且唯一，重复返回 ErrQuestExists，数量到上限返回 ErrQuestLimit；目标归属已登记任务，目标标识全局唯一，上限必须为正。
2. 每个目标维护独立计数与上限；计数达到上限进入 capped，之后只读；冻结进入 frozen，冻结后拒绝一切计数且计数保持不变。
3. 一次事件可携带多个目标，按目标分别截取上限内增量，每个目标只记剩余量与事件数量中的较小者，超出部分直接丢弃，不结转到任何目标或后续事件。
4. 事件标识为空、目标列表为空、数量非正或超过单事件上限返回错误；目标不存在时整批拒绝；同一事件里重复出现的目标标识按无效事件拒绝。
5. 同一目标按帧号推进，帧号小于该目标最近一次计入帧号的事件返回 out_of_order 且不改变计数，等于或大于才允许计入；同一事件重复投递按事件与目标的去重键只计一次。
6. 冻结操作重复调用返回首次冻结帧与同一记录，未知目标返回 ErrObjectiveNotFound；已冻结目标再冻结不改变状态。
7. 替换目标只允许在任务提交前：旧目标立即冻结并保留原计数，新目标从零开始且上限独立；旧目标之后不再接受计数。替换后紧接着提交时，提交快照按旧目标的冻结计数与新目标的零计数分别生成，两者互不覆盖。
8. 提交任务是只读动作：返回该任务全部目标的当前计数快照，不反写计数；重复提交返回同一结果；提交后该任务的目标不再接受计数，替换请求返回 ErrQuestSubmitted。
9. 并发计入同一目标时只取到上限，最终计数不超过上限，事件数量充足时所有成功增量之和恰好等于上限。
10. 快照覆盖任务、目标、计数、冻结帧与最近帧号；恢复后进度与上限一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：同一目标的计数按帧号单调推进，同帧并发只允许记到上限；超出部分一律丢弃且不结转；提交只读；快照恢复不得改变计数与冻结帧。请交回一次三目标共享事件前后的计数与丢弃明细，以及冻结目标在同帧事件后的计数对照。

## 运行方式

```bash
go test ./...
```
