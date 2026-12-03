# batch57-go-game-dev-08

## 题面

队伍副本的保底名额出现了同一名队员连续多轮拿到保底物品的情况，掉线队员回归后保底计数被清零，同一件掉落物在一次掉落里提交两次还会被重复计入。需要把每轮保底名额的归属做成可复现、可恢复的记录。

范围：模块 gsb/batch57-go-game-dev-08，文件 loot_guarantee_rotation.go，包名 task，核心类型 LootGuaranteeRotation。只使用标准库，测试不读系统时钟。

公开接口：
NewLootGuaranteeRotation(cfg RotationConfig) *LootGuaranteeRotation
Config() RotationConfig
Join(playerID string) (Player, error)
SuspendPlayer(playerID string) (Player, error)
ResumePlayer(playerID string) (Player, error)
OpenRound(roundID string) (Round, error)
AssignGuarantee(roundID, itemID string) (Grant, error)
AdvanceCursor(roundID string) (RotationState, error)
CloseRound(roundID string) (Round, error)
State(roundID string) (RotationState, bool)
PlayerOf(playerID string) (Player, bool)
RoundOf(roundID string) (Round, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. Join 按调用先后给队员定 JoinOrder，从 1 递增；空标识、重复标识、超过 MaxPlayers 分别返回 ErrInvalidPlayer、ErrPlayerExists、ErrPlayerLimit。
2. 轮转游标是一个只增的步号。归属队员取全名单按 JoinOrder 升序排列后第（步号对名单人数取余）位；该位已挂起时沿名单继续向后找第一个在场且本轮未获名额的队员，找到后步号加一；名单只由 Join 追加，不因挂起或恢复而改变顺序。
3. OpenRound 在名单里没有在场队员时返回 ErrRoundNoPlayers；空轮次标识、重复轮次标识、超过 MaxRounds 分别返回 ErrInvalidRound、ErrRoundExists、ErrRoundLimit；新轮次状态为 open，并记录开启时的步号；开启失败时不创建任何轮次记录。
4. 第一次成功授予后轮次进入 assigning；轮次为 closed 时 AssignGuarantee 返回 ErrRoundState。
5. 同一轮内同一件物品只计一次：第二次提交返回状态 already_counted 的 Grant，带回首次的队员与序号，步号和队员计数都不变；同一件物品换到新一轮可以再次计入；重复判定只按物品标识。
6. 每轮授予名额不得超过 GuaranteesPerRound，超出返回 ErrBudgetExhausted；每名队员在一轮内最多获得一次名额，在场队员都已获得时同样返回 ErrBudgetExhausted，此时再提交新物品不改变步号。
7. 挂起队员保留 GuaranteeCount，但不占本轮名额；SuspendPlayer 对已挂起队员返回 ErrPlayerState，ResumePlayer 对在场队员同样返回 ErrPlayerState。
8. AdvanceCursor 只把步号推进一位且不授予名额，返回推进后的 RotationState，其中 NextPlayerID 按第 2 条算出。
9. 本轮只剩挂起队员时名额可以空置，AssignGuarantee 返回状态 vacant 的 Grant 且步号不变；中途加入的队员按 Join 顺序接在名单末尾，步号不因名单变化回退。
10. CloseRound 只能关闭 open 或 assigning 的轮次，重复关闭返回 ErrRoundState；关闭后不能再授予名额，已有的授予记录原样保留。
11. State、PlayerOf、RoundOf 只读，未知标识返回 false，不得改动任何记录。

硬约束：
- 顺序与幂等：步号只增不回退；同一物品在同一轮重复提交不产生第二条授予记录；同一队员在同一轮最多一次名额。
- 并发与原子：AssignGuarantee 与 AdvanceCursor 整体互斥；并发提交三件不同物品时，三笔授予必须落在三名不同队员身上，且步号恰好推进三次。
- 快照与恢复：Snapshot 保存名单、队员计数、轮次与步号；Restore 整体替换，遇损坏数据返回 ErrBadSnapshot 并保留原有状态；恢复后步号与队员计数必须和快照一致。

验收：交回可运行的 go test ./...，覆盖轮转顺序、物品去重、每轮预算、挂起与恢复、并发授予和快照恢复；不得改动测试，也不要把结果按固定标识写死。

## 运行方式

```
cd batch57-go-game-dev-08
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch57-go-game-dev-08`
- 包名：`task`
- 实现文件：`loot_guarantee_rotation.go`
- 测试文件：`tests/test_loot_guarantee_rotation_test.go`
