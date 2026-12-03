# batch57-go-game-dev-18 / cast_interrupt_arbiter

模块路径：`gsb/batch57-go-game-dev-18`
包名：`task`
实现文件：`cast_interrupt_arbiter.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-18` 导入实现）

## 题面

首领战里打断判定错乱：优先级 1 的打断压过了抗性 2 的施法；同一帧两个打断各自扣了一次冷却，施法只被打断一次却有双倍冷却；抗性在起手后提高，打断仍按起手时的旧阶位判定；施法最后一 tick 与打断同帧到达时，两个终态同时写入；回放同一段帧序列，得到的冷却 tick 与首轮不同。请实现模块 gsb/batch57-go-game-dev-18 的文件 cast_interrupt_arbiter.go，包名 task，核心类型 CastInterruptArbiter，只依赖标准库；施法条与冷却只按 tick 推进。

公开方法与签名：
NewCastInterruptArbiter(cfg CastConfig) *CastInterruptArbiter
Config() CastConfig
RegisterSpell(spellID string, castTicks, resistance, cooldownTicks int) (SpellSpec, error)
BeginCast(casterID, spellID string) (Cast, error)
AdvanceCast(casterID string, ticks int) (Cast, error)
Interrupt(casterID string, event InterruptEvent) (InterruptResult, error)
ResolveFrame(casterID string, ticks int, events []InterruptEvent) (FrameResult, error)
ShiftResistance(casterID string, delta int) (int, error)
CastStateOf(casterID string) (Cast, bool)
CooldownOf(casterID string) (int, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 登记校验：法术标识为空返回 ErrInvalidSpell；施法 tick 不在 1 到 MaxCastTicks 返回 ErrCastTicksRange；抗性不在 0 到 MaxResistance 返回 ErrResistanceRange；冷却不在 0 到 MaxCooldownTicks 返回 ErrCooldownRange；重复标识返回 ErrSpellExists；法术数达到 MaxSpells 返回 ErrSpellLimit。
2. BeginCast 的施法者标识为空返回 ErrInvalidCaster，法术不存在返回 ErrSpellNotFound；起手后状态为 casting、剩余 tick 等于登记值、抗性等于登记抗性；正在施法再次起手返回 ErrAlreadyCasting，冷却未清空返回 ErrCasterCooldown，施法者数达到 MaxCasters 返回 ErrCasterLimit。
3. AdvanceCast 只接受正 tick，0 或负数返回 ErrInvalidTicks，未知施法者返回 ErrCasterNotFound；casting 状态按 tick 扣减，归零进入 completed；interrupted 状态只扣减冷却，归零回到 idle；completed 与 idle 状态不再接受新的打断。
4. Interrupt 的打断来源为空返回 ErrInvalidInterrupt，优先级不在 0 到 MaxPriority 返回 ErrPriorityRange，未知施法者返回 ErrCasterNotFound，非 casting 状态返回 ErrNoActiveCast。
5. 打断优先级不低于当前有效抗性才生效；低于抗性时返回 Applied 为假、Resisted 为真，施法保持 casting，剩余 tick 与冷却都不变。
6. 打断生效后施法进入 interrupted，剩余 tick 归零，冷却取法术登记的冷却值，并记录打断来源；同一施法的冷却只结算一次。
7. 抗性按提交打断这一刻的有效值判定，不读起手时的快照；ShiftResistance 只允许在 casting 状态调用，否则返回 ErrNoActiveCast，结果夹在 0 到 MaxResistance 之间。
8. ResolveFrame 先校验全部事件，再推进本帧施法条：若本帧推进后施法完成，则本帧不再结算打断；否则取优先级最高者判定一次，优先级相同取来源标识字典序最小者。
9. 帧内所有事件只产生一个终态：生效时 Resisted 等于事件数减一、冷却只扣一次；全部被抗性挡下时 Resisted 等于事件数、施法继续。
10. 同一施法者的打断判定串行化：并发提交多个打断时只有一个生效，其余返回 ErrNoActiveCast，冷却不会叠加；被拒绝的提交不改变剩余施法 tick 与冷却。
11. 快照覆盖法术、施法记录与冷却；Restore 校验失败返回 ErrBadSnapshot 且现有内容不变，成功后剩余施法 tick、抗性偏移与冷却可继续推进到同一终态。

硬约束：同帧只取最高优先级，平局按来源标识稳定裁决；抗性以提交时为准；一次打断只扣一次冷却；施法条与冷却按逻辑 tick 推进；恢复整体替换。

交付时请给出一个施法帧的结算表：帧内每个打断的来源与优先级、最终生效者、剩余施法 tick 与冷却 tick，并说明被抗性挡下的次数；表中数值必须能由登记值与帧内 tick 推出。

## 运行方式

```bash
go test ./...
```
