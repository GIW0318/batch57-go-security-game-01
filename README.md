# batch57-go-game-dev-27 / ready_check_gate

模块路径：`gsb/batch57-go-game-dev-27`
包名：`task`
实现文件：`ready_check_gate.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-27` 导入实现）

## 题面

团本开打前的就绪检查在两名队员未回复时被判成通过，缺席被当成默认就绪；同一队伍在冷却内连续发起两次检查，第二次覆盖了第一次的窗口；窗口关闭后一名队员补发的回复又把结论翻成通过。请在模块 `gsb/batch57-go-game-dev-27` 的文件 `ready_check_gate.go` 中实现包名 `task`、核心类型 `ReadyCheckGate` 的就绪检查。

公开接口：
NewReadyCheckGate(cfg ReadyCheckConfig) *ReadyCheckGate
Config() ReadyCheckConfig
StartCheck(checkID, partyID string, roster []string, atTick int64) (ReadyCheck, error)
ReplyReady(checkID, playerID string, atTick int64) (ReadyCheck, error)
ReplyDecline(checkID, playerID string, atTick int64) (ReadyCheck, error)
CloseWindow(checkID string, atTick int64) (ReadyCheck, error)
AbsentList(checkID string) []string
CooldownOf(partyID string, atTick int64) int64
CheckOf(checkID string) (ReadyCheck, bool)
RemoveMember(checkID, playerID string) (ReadyCheck, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 检查标识与队伍标识非空，空白返回 ErrInvalidCheck；重复检查标识返回 ErrCheckExists；同一队伍已有 checking 状态的检查时返回 ErrCheckPending；检查记录总数到 MaxChecks 上限返回 ErrCheckLimit。
2. 队员列表非空、无空白项、无重复项，超过 MaxPlayers 返回 ErrMemberLimit，其他不合法返回 ErrInvalidMember；创建时固定名单与窗口结束 tick，窗口结束 tick 为开始 tick 加 WindowTicks。
3. 回复只允许名单内队员，否则 ErrNotMember；同一队员只能回复一次，重复返回 ErrAlreadyReplied；回复记录带上逻辑 tick 与就绪标记。
4. 窗口区间为开始 tick 到开始 tick 加 WindowTicks，结束 tick 及之后到达的回复返回 ErrWindowElapsed，只增加迟到计数，不记入有效回复，也不改变结论。
5. CloseWindow 在仍有未回复队员且未到窗口结束 tick 时返回 ErrWindowOpen；全员已回复时允许提前关窗。
6. 关窗时一次写入结论：任一拒绝返回 failed 与 declined；否则存在缺席返回 failed 与 absent；否则返回 passed 与 passed。缺席名单按队员标识升序写入，缺席不算就绪。
7. 关窗后状态不再是 checking，再次关窗或回复返回 ErrCheckClosed；已写入的结论与缺席名单不再改写。
8. 关窗时写入关闭 tick，并为该队伍记录冷却结束 tick，值为关闭 tick 加 CooldownTicks；CooldownOf 返回剩余 tick，无记录或已过返回 0。
9. 冷却内同一队伍再次 StartCheck 返回 ErrCooldown，到冷却结束 tick 起允许；冷却按队伍独立计算，不影响其他队伍。
10. AbsentList 在关窗后返回升序缺席名单，未关窗返回空；CheckOf 返回检查副本，未知标识返回 false。
11. 检查期间队员被移出时，该队员从名单移除，其已有回复一并移除，不阻塞全员回复判定；移除未知队员返回 ErrNotMember，关窗后移除返回 ErrCheckClosed。
12. 窗口结束与最后一名队员的回复发生在同一 tick 时，按窗口先结束处理，该回复记为迟到，不能改变已经写入的缺席结论。

硬约束：所有窗口、回复与冷却都按传入的逻辑 tick 计算，不读墙钟，同一调用只用一个 tick；每条回复与关窗结论在同一临界区完成，并发回复同一队员只能记一次，关窗后不能再插入回复；检查标识、队伍开放检查、队员数、记录数与冷却状态受配置上限约束；快照保存名单、回复、窗口结束 tick、结论、缺席与各队伍冷却，恢复后继续按原窗口收尾，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

交付时把一次检查的名单、每条回复的 tick、关窗 tick 与缺席名单按顺序列出，并给出冷却剩余 tick 的变化；所有用例通过，不得修改用例或按固定输入写死。

## 运行方式

```bash
go test ./...
```
