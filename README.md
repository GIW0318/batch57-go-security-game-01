# batch57-go-game-av-04 / mix_overflow_router

模块路径：`gsb/batch57-go-game-av-04`
包名：`task`
实现文件：`mix_overflow_router.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-av-04` 导入实现）

## 题面

对局音频在密集技能同时触发时出现爆音：子总线的预算已经用满，声部却继续往祖父总线借位，计量也被记到了父总线，结算时整条链路的用量对不上。另有声部在父总线同样满载时仍然被接收，释放时又把借位还给了子总线，导致后续帧的余量越算越多。请在模块 `gsb/batch57-go-game-av-04` 的文件 `mix_overflow_router.go` 里实现包名 `task`、核心类型 `MixOverflowRouter` 的混音总线溢出路由，只用标准库。

公开方法签名：
NewMixOverflowRouter(cfg RouterConfig) (*MixOverflowRouter, error)
Config() RouterConfig
AddBus(busID, parentID string, budget int) (BusNode, error)
SetBudget(busID string, budget int) (BusNode, error)
AddVoice(voiceID, busID string, priority int) (Voice, error)
RequestVoice(voiceID string) (VoicePlacement, error)
Release(voiceID string) (VoicePlacement, error)
Meter(voiceID string) (VoicePlacement, error)
AdvanceFrame() int
FrameOverflows() int
BusState(busID string) (BusNode, bool)
VoiceState(voiceID string) (Voice, bool)
Explain(voiceID string) (PlacementExplanation, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置项 PriorityThreshold 不得为负，MaxOverflowsPerFrame 必须为正，否则构造返回 ErrInvalidConfig。
2. AddBus 的标识不得为空、预算不得为负；父子关系只允许指向已存在的总线；第一条空父标识的总线是根总线，再出现根总线返回 ErrRootExists；重复标识返回 ErrBusExists。
3. AddVoice 的标识不得为空、优先级不得为负，原子总线必须存在；重复标识返回 ErrVoiceExists；新声部处于 idle。
4. RequestVoice 先看声部自己的原子总线：已用小于预算时直接占用并把载体记为原子总线；声部已放置时重复请求返回同一结果且不重复计数，未放置的声部不占用任何预算。
5. 原子总线用满时才向直接父总线申请溢出，最多一跳：父总线必须存在、还有余量、声部优先级不低于 PriorityThreshold，且本帧已接收溢出数小于 MaxOverflowsPerFrame；任一不满足返回 ErrBusFull 且用量不变。
6. 溢出成功后只增加父总线的已用与溢出接收计数，原子总线的已用保持不变；计量归属始终是原子总线，载体总线单独记录。
7. 每帧的溢出接收数上限由 MaxOverflowsPerFrame 决定，AdvanceFrame 推进帧号并把本帧计数清零；FrameOverflows 返回当前帧已接收的溢出数。
8. Release 只在声部已放置时释放：直接放置的归还原子总线，溢出放置的归还载体总线；释放后声部回到 idle，重复 Release 返回首次释放结果且不再减少任何用量。
9. SetBudget 不允许把预算调到低于当前已用，否则返回 ErrBudgetBelowUsed；上调预算后新的溢出判断立即按新预算生效。
10. Meter 只对已放置声部返回值，未放置返回 ErrVoiceNotPlaced；Explain 对已放置声部给出 direct 或 overflow_to_parent，对未放置声部给出最近一次拒绝原因。
11. 快照保存总线、声部、放置结果与帧计数，恢复后计量归属与载体不变；损坏载荷返回 ErrBadSnapshot 且现有内容不变。
12. 并发请求与释放必须串行：同一批声部并发请求时总用量不超过父总线预算，同一声部并发请求只产生一次占用。

硬约束：溢出最多一跳且只向直接父级申请；父级无余量时直接拒绝，不允许继续向上；溢出后计量仍记原子总线归属；每帧溢出接收数量受预算限制。交付时请给出一次溢出前后的两份总线用量表，标出声部、原子总线、载体总线与计量归属四列，并说明被拒绝的声部落在哪个原因码上，原因码必须与当次拒绝条件一致。

## 运行方式

```bash
go test ./...
```
