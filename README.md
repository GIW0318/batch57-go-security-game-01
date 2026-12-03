# batch57-go-game-av-05 / tick_cadence_governor

模块路径：`gsb/batch57-go-game-av-05`
包名：`task`
实现文件：`tick_cadence_governor.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-av-05` 导入实现）

## 题面

对局从后台切回后出现了一段异常的加速：同一呈现帧号被推进两次，第二次又额外跑了若干逻辑 tick，画面比输入端快了半拍；另一些帧因为积压太久，单帧一口气追了过多 tick，追帧结束后既没有欠账计数，也找不到任何可解释的痕迹。帧预算由外部以整数给出，逻辑 tick 长度固定，呈现节奏按固定的 tick 数推进。请在模块 `gsb/batch57-go-game-av-05` 的文件 `tick_cadence_governor.go` 中实现包名 `task`、核心类型 `TickCadenceGovernor` 的帧预算折算与追帧额度。

公开接口（签名需与下列接口逐字一致）：
NewTickCadenceGovernor(cfg CadenceConfig) *TickCadenceGovernor
Config() CadenceConfig
SetCatchUpCap(cap int) error
BeginFrame(frame uint64, budget int) (FrameResult, error)
AddBudget(units int) error
RunTicks() (FrameResult, error)
Present() (FrameResult, error)
Pending() int
Tick() uint64
PresentFrame() uint64
Stats() CadenceStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为与边界：
1. tick 长度、呈现节奏与初始追帧上限都在构造时给定且必须为正；不满足时任何帧操作返回 ErrInvalidConfig。追帧上限至少为 1，调小只影响之后执行的帧，不撤销已执行的 tick。
2. 帧号必须从 1 起逐个递增：未打开帧时首个帧号必须是 1，已结算后下一帧必须是上一帧加一，跳号或回退返回 ErrFrameOrder；已有一帧处于打开状态时再开帧返回 ErrFrameOpen。
3. 帧预算由 BeginFrame 给出，必须为非负整数；AddBudget 只能在打开帧内追加非负整数，越界返回 ErrBudgetRange 且不改变累加器；没有打开帧时调用 RunTicks、Present、AddBudget 返回 ErrNoFrame。
4. 累加器只按整数预算累加；RunTicks 以固定 tick 长度为一步消费，本次可执行 tick 数为累加器除以 tick 长度的整数商，余数留在累加器中，不允许出现负累加器。
5. 每帧执行的 tick 总数受追帧上限约束：一次或多次 RunTicks 累计不得超过上限；超过时多余的可执行 tick 不再执行，其对应预算被丢弃并计入欠账，欠账可通过 Pending 与 Stats 读取。
6. 呈现节奏按固定 tick 数推进：自上次呈现以来累计 tick 数每达到一段节奏就推进一个呈现帧号，一次 Present 可推进多个呈现帧；未达到节奏时 Present 只结算当前帧，不推进呈现帧号。
7. Present 结算当前帧并关闭它，结算后该帧的 tick 总数、tick 号、呈现帧号与欠账构成最终结果。同一呈现帧号再次 BeginFrame 只返回已结算结果并标记为陈旧，不重复执行 tick、不改变任何计数；陈旧状态下的 RunTicks 与 Present 同样原样返回。
8. 预算为零时本帧不执行 tick，但 Present 仍要正常结算该帧，不报错，也不改变累加器与欠账。
9. 预算极大触发追帧上限时，按上限执行，其余部分记入欠账，不能一次性跑完，也不能把欠账清零或回填到下一帧。
10. 帧预算恰为 tick 长度的整数倍时，本次消费后余数为零，不产生欠账，也不得把余数记成负值或凭空补 tick。
11. 欠账只增不减：除非显式重建，任何执行路径都不得减少 Pending；Stats 的帧数、总 tick 数、呈现帧数、累加器、欠账与上限必须在同一时刻彼此一致。
12. 快照保存配置、累加器、tick 号、呈现帧号、上次呈现 tick、欠账、当前帧与已结算结果；恢复后继续推进必须与未中断的执行逐 tick 一致；损坏载荷返回 ErrBadSnapshot 且现有状态不变。并发调用必须以锁串行，AddBudget 与 RunTicks 交错时也不能丢失或重复预算。

硬约束：帧序严格递增且已结算帧号幂等；每帧 tick 数有硬上限，超限部分只能记为欠账；累加器与欠账都不允许为负；快照恢复后继续推进要与未中断执行完全一致。交付时请给出两段对照：一段是预算恰好被 tick 长度整除的帧，一段是预算超过追帧上限的帧，分别写清执行数、余数、欠账和呈现帧号的变化，并指出重复帧号为什么没有产生第二次执行。

## 运行方式

```bash
go test ./...
```
