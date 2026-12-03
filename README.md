# batch57-go-game-dev-17 / cooldown_charge_tracker

模块路径：`gsb/batch57-go-game-dev-17`
包名：`task`
实现文件：`cooldown_charge_tracker.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-17` 导入实现）

## 题面

战斗结算里出现了充能错位：同一个技能在同一段逻辑 tick 序列下，本应恢复的层数比登记值少一层；切回主城后，登记为跨场景保留的技能被补满，而登记为重置的技能反而带着残余进度；把冷却缩减调到上限后，单层恢复所需的 tick 反而低于登记下限；两次施放之间累计的进度在施放后丢失；同一段 tick 被拆成两次推进，恢复结果也不一样。请实现模块 gsb/batch57-go-game-dev-17 的文件 cooldown_charge_tracker.go，包名 task，核心类型 CooldownChargeTracker，只依赖标准库；推进只认逻辑 tick。

公开方法与签名：
NewCooldownChargeTracker(cfg ChargeConfig) *CooldownChargeTracker
Config() ChargeConfig
RegisterSkill(skillID string, maxCharges, baseRecoverTicks int, keepAcrossScenes bool) (SkillCharge, error)
Cast(skillID string) (CastReceipt, error)
AdvanceTick(ticks int) ([]TickChange, error)
ChargeOf(skillID string) (int, bool)
ProgressOf(skillID string) (int, bool)
ReduceCooldown(skillID string, percent int) (SkillCharge, error)
SceneSwitch(sceneID string) ([]SceneChange, error)
SkillStateOf(skillID string) (SkillCharge, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 登记校验：技能标识去空白后为空返回 ErrInvalidSkill；充能层数不在 1 到 MaxCharges 返回 ErrChargeLimit；基础恢复 tick 不在 MinRecoverTicks 到 MaxRecoverTicks 返回 ErrRecoverRange；重复标识返回 ErrSkillExists；技能数达到 MaxSkills 返回 ErrSkillLimit。
2. 新登记技能立即以满层、进度 0、恢复步长等于基础 tick 的状态可用；层数、进度与步长分别可由 ChargeOf、ProgressOf、SkillStateOf 读出，未知标识返回 false；步长在登记后只有 ReduceCooldown 能改动。
3. Cast 先扣一层再返回回执，层数不足返回 ErrNoCharge 且层数与进度都不变；施放不清空已累计进度；未知技能返回 ErrSkillNotFound。
4. AdvanceTick 只接受正 tick，0 或负数返回 ErrInvalidTicks 且不改任何状态；返回的变更按技能标识升序排列。
5. 每累计一个恢复步长的 tick 恢复一层并扣掉该步长，余量留到下一次；层数到达上限后不再累计，进度归零，再次施放从零开始。
6. 恢复步长按基础 tick 与 100 减累计缩减的差相乘后除以 100 再向上取整，且不低于 MinRecoverTicks；累计缩减超过 MaxReductionPercent 返回 ErrCooldownRange 且不改变已累计缩减。
7. ReduceCooldown 生效后立即按新步长结算已有进度，满一步即恢复一层，余量保留；结算本身不消耗 tick。
8. SceneSwitch 的场景标识为空返回 ErrInvalidScene；keepAcrossScenes 为真的技能保留层数与进度，其余回到满层、进度 0；返回项按技能标识升序。
9. 所有会改动层数或进度的入口必须串行化：同一技能被并发施放时，成功次数恰好等于可用层数，其余全部返回 ErrNoCharge；返回的变更列表与内部状态来自同一次加锁。
10. Snapshot 导出全部技能记录；Restore 校验失败返回 ErrBadSnapshot 且现有状态不变，成功后层数、进度、缩减与跨场景标记与导出时一致，并可继续推进。
11. 同一 tick 序列重复执行得到相同结果，不读取系统时钟、不使用随机源。

硬约束：层数、进度与步长三者的换算只有一种口径；恢复步长有下限；累计缩减有上限；跨场景规则只按登记值执行；施放与推进对并发调用保持原子；快照恢复要么全部生效要么完全不生效；任何一次推进的结果只由当前层数、进度、步长与 tick 数决定。

交付时请把切换场景前后每个技能的层数、进度与是否保留并排列出，并说明缩减变更后第一次推进恢复了几层、剩余进度是多少，两列必须与登记值对得上；若两次推进被合并或拆开，最终层数与剩余进度必须一致。

## 运行方式

```bash
go test ./...
```
