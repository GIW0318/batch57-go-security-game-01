# batch57-go-game-render-15 / dynamic_resolution_governor

模块路径：`gsb/batch57-go-game-render-15`
包名：`task`
实现文件：`dynamic_resolution_governor.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-render-15` 导入实现）

## 题面

帧预算已经连续多帧超标，分辨率比例却在两级之间来回跳；同一帧里前半段用旧比例、后半段用新比例，画面出现横向撕裂；冷却还没结束就上调，冷却结束后第一帧尖峰又把上调顶掉。请在模块 gsb/batch57-go-game-render-15 的文件 dynamic_resolution_governor.go 里实现包名 task、核心类型 DynamicResolutionGovernor 的动态分辨率裁决；一切以逻辑帧号推进，不读真实时钟，也不依赖真实图形设备。

关键方法签名：
NewDynamicResolutionGovernor(cfg GovernorConfig) *DynamicResolutionGovernor
Config() GovernorConfig
SetSteps(scales []float64) error
SetLimits(minScale, maxScale float64) error
SetBudget(budget int64) error
SetHysteresis(overFrames, spareFrames, cooldownFrames int) error
BeginFrame() (int64, error)
RecordCost(cost int64) error
Decide() (StepDecision, error)
Apply() (ResolutionSetting, error)
Current() ResolutionSetting
Stats() GovernorStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置只在帧边界修改：一帧已经记录开销或已经应用比例后再调用 SetSteps、SetLimits、SetBudget、SetHysteresis 一律返回 ErrMidFrame，配置保持原值；尚未记录开销也未应用比例的新帧可以调整。
2. SetSteps 接收 1 到配置上限个离散比例，取值必须在 0 与 1 之间且不含 0，严格递增，并全部落在当前上下限内；空列表、越界或重复比例返回 ErrInvalidStep，超个数返回 ErrStepLimit。设置成功后当前比例取最大一档，连续计数与冷却清零。
3. SetLimits 要求 0 小于下限、下限不大于上限、上限不大于 1；已有比例档落在新范围外时返回 ErrInvalidLimit 并保持原值。
4. SetBudget 的预算必须为正，否则 ErrInvalidBudget；SetHysteresis 的超预算帧数、富余帧数、冷却帧数都必须为正，否则 ErrInvalidHysteresis。
5. BeginFrame 结算上一帧；上一帧没有 RecordCost 就再次 BeginFrame 返回 ErrFrameNotSampled 且帧号不变。结算规则：开销大于预算记一次超预算并把富余连续数清零；小于预算反之；两者恰好相等既不算超预算也不算富余，两个连续数都清零。
6. 每帧只能记录一次开销：重复 RecordCost 返回 ErrAlreadySampled，负开销返回 ErrInvalidCost，未开帧返回 ErrNoFrame。记录成功不改变当前比例。
7. 下调条件：连续超预算帧数达到阈值且当前不是最低档，Decide 给出 down 与相邻低一档；连续数不足给 hold；已在最低档仍超预算时给 hold 且 AtFloor 为真，并累计最低档超预算帧数，不再下调。
8. 上调条件：连续富余帧数达到阈值、冷却为零且当前不是最高档，Decide 给出 up 与相邻高一档；冷却未结束给 hold 且原因 cooldown。
9. 冷却：一次下调生效后冷却帧数置为配置值，之后每结算一帧减一，减到零才允许上调；上调不设冷却。冷却结束的那一帧如果超预算，上调取消并重新累计超预算连续数。
10. 每帧最多变一档：Apply 只应用相邻一档，同一帧第二次 Apply 返回 ErrMidFrame；Apply 必须在开帧后、RecordCost 之前调用，已经记录开销再调用返回 ErrMidFrame；未开帧时 Apply 返回 ErrNoFrame。任意一次切换生效后两个连续数都清零，比例只在已开的帧上生效。
11. Current 返回当前帧号、比例、当前档与是否已应用；Stats 返回帧数、采样数、下调次数、上调次数、最低档超预算帧数、最近开销、预算与当前比例。
12. 并发 RecordCost 对同一帧只能有一个成功，其余返回 ErrAlreadySampled，采样数不重复累加；快照覆盖比例档、上下限、预算、阈值、帧号、连续计数、冷却、开帧与采样标记，恢复整体生效，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：下调必须先攒够连续超预算帧数，上调必须先攒够连续富余帧数并等冷却归零；单帧尖峰不足以触发任何切换；每帧最多调整一档，比例只在帧边界生效；所有判定由帧号与帧内开销唯一确定。交回时给出连续超预算与连续富余两段帧序列上的档变化表、冷却期间的裁决结果，以及并发写开销后采样数。

## 运行方式

```bash
go test ./...
```
