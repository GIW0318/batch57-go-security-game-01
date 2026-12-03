# batch57-go-game-dev-20 / threat_table_arbiter

模块路径：`gsb/batch57-go-game-dev-20`
包名：`task`
实现文件：`threat_table_arbiter.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-20` 导入实现）

## 题面

副本战斗里同一只怪物的目标在两名玩家之间来回跳：一名玩家只高出一点点就被抢走目标，几帧后又跳回来；嘲讽已经生效，目标仍被更高仇恨的玩家抢走；被击杀玩家的仇恨没有清零，下一帧又成了最高仇恨被选中；目标每帧都在变，日志里看不出哪一次切换有依据。请在模块 gsb/batch57-go-game-dev-20 的文件 threat_table_arbiter.go 里实现包名 task、核心类型 ThreatTableArbiter 的仇恨表裁决器。

关键方法签名：
NewThreatTableArbiter(cfg ThreatConfig) *ThreatTableArbiter
Config() ThreatConfig
AddEnemy(enemyID string) (EnemyState, error)
AddThreat(enemyID, playerID string, amount int64) (ThreatRecord, error)
Taunt(enemyID, playerID string, durationTicks int) (TauntState, error)
AdvanceTick(ticks int) ([]TargetChange, error)
TopTarget(enemyID string) (TargetChoice, bool)
SwitchIfOver(enemyID string) (TargetChoice, error)
ClearOnDeath(enemyID, playerID string) (ThreatRecord, error)
ThreatOf(enemyID, playerID string) (ThreatRecord, bool)
ThreatTable(enemyID string) []ThreatRecord
TauntOf(enemyID string) (TauntState, bool)
TargetHistory(enemyID string) []TargetChange
CurrentTick() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. AddEnemy：标识空白返回 ErrInvalidEnemy，重复返回 ErrEnemyExists，数量达到 MaxEnemies 返回 ErrEnemyLimit。
2. AddThreat：玩家标识空白返回 ErrInvalidPlayer，增量不大于 0 返回 ErrInvalidAmount，敌人不存在返回 ErrEnemyNotFound；同一敌人下玩家数达到 MaxPlayersPerEnemy 返回 ErrPlayerLimit，已有玩家继续追加不受此限；累计值按 MaxThreatPerPlayer 截断。
3. 仇恨与嘲讽到期只按 tick 推进：CurrentTick 从 0 开始，AdvanceTick 传负数返回 ErrInvalidTicks，传 0 不改任何状态，每次推进逐 tick 处理到期；一次推进跨越多个到期点时，各到期点按各自的 tick 记录。
4. ThreatTable 只列存活玩家并按仇恨从高到低排序；仇恨相等时按玩家标识升序，保证同一状态多次查询顺序一致；同一玩家重复登记沿用同一记录累计，不新增行。
5. SwitchIfOver：没有目标时取当前最高仇恨并记录 initial；已有目标时新最高仇恨必须达到当前目标仇恨的 SwitchPercent 才切换，不足则保持并返回 within_threshold；最高仇恨仍是当前目标时返回 kept。
6. 目标只能由 SwitchIfOver 或嘲讽到期触发切换，追加仇恨本身不改目标；每次切换在 TargetHistory 追加一条，含来源、去向、原因与 tick，历史按 tick 与发生顺序排列，可重放。
7. Taunt：嘲讽者必须在表中且存活，持续 tick 在 1 到 MaxTauntTicks 之间，否则分别返回 ErrPlayerNotFound、ErrPlayerDead、ErrTauntDuration；已有生效嘲讽返回 ErrTauntActive；嘲讽立即把目标置为嘲讽者并记录 taunt_applied，到期时刻等于当前 tick 加持续 tick。
8. 嘲讽生效期间 SwitchIfOver 返回嘲讽者并标注 taunt_locked，不比较阈值也不追加记录；到期的那一次推进只按当前最高仇恨重选一次并记录 taunt_expired，之后不再重复记录。
9. 嘲讽者死亡后的目标回落：嘲讽立即失效、目标清空，下一次 SwitchIfOver 按最高仇恨重新选取，不保留已死亡玩家的强制权。
10. ClearOnDeath：未知玩家返回 ErrPlayerNotFound，重复结算返回 ErrPlayerDead，死亡玩家不能追加仇恨或发起嘲讽；仇恨清零并标记死亡，若该玩家正是当前目标，目标清空并记录 target_dead。
11. 并发与原子：同一敌人的追加、嘲讽、推进在同一临界区完成，并发追加同一玩家不丢增量。
12. 快照与恢复：Snapshot 覆盖敌人、仇恨、当前目标、嘲讽窗口、切换历史、tick 与限制；Restore 校验魔数、版本、玩家与目标的引用关系、嘲讽窗口的合法性，失败返回 ErrBadSnapshot 且现有内容不变；恢复后 tick、嘲讽到期与历史延续一致。

交付时给出一次完整推演：初始目标、嘲讽生效、嘲讽到期、死亡清理四个时刻的 TopTarget 与 TargetHistory，原因与 tick 必须逐条对得上。

## 运行方式

```bash
go test ./...
```
