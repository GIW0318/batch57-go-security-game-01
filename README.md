# batch57-go-game-dev-26 / party_leader_transfer

模块路径：`gsb/batch57-go-game-dev-26`
包名：`task`
实现文件：`party_leader_transfer.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-26` 导入实现）

## 题面

跨夜团队副本进行到一半，队长发起移交后同时向两名候选人发出了征询，两人都收到提示；其中一人拒绝后队伍显示没有队长；征询期间新队员还能被拉进队伍，最后一名候选人到期后移交记录仍停在征询中。请在模块 `gsb/batch57-go-game-dev-26` 的文件 `party_leader_transfer.go` 中实现包名 `task`、核心类型 `PartyLeaderTransfer` 的队长移交。

公开接口：
NewPartyLeaderTransfer(cfg TransferConfig) *PartyLeaderTransfer
Config() TransferConfig
CreateParty(partyID, leaderID string) (PartyState, error)
InvitePlayer(partyID, playerID string, atTick int64) (PartyState, error)
LeaveParty(partyID, playerID string) (PartyState, error)
MarkOffline(partyID, playerID string, atTick int64) (PartyState, error)
ProposeTransfer(partyID string, candidates []string, atTick int64) (TransferRecord, error)
OfferNext(partyID string, atTick int64) (TransferRecord, error)
AcceptOffer(partyID, playerID string, atTick int64) (TransferRecord, error)
DeclineOffer(partyID, playerID string, atTick int64) (TransferRecord, error)
AbortTransfer(partyID string, atTick int64) (TransferRecord, error)
TransferStateOf(partyID string) (TransferRecord, bool)
PartyStateOf(partyID string) (PartyState, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 队伍标识与队长标识非空且唯一；空白返回 ErrInvalidParty，重复返回 ErrPartyExists；新队伍只有队长一名队员，邀请未冻结。
2. 邀请只在未冻结时接受：空白 ErrInvalidParty，队伍不存在 ErrPartyNotFound，移交期间 ErrInviteFrozen，已在队伍 ErrMemberExists，人数到 MaxPlayers 上限 ErrPartyFull；队员按加入顺序追加。
3. 队长不能直接离队，返回 ErrLeaderCannotLeave；非队长队员在任何阶段都可离队，未知队员 ErrMemberNotFound；MarkOffline 记录离线，重复调用保持幂等，未知队员 ErrMemberNotFound。
4. 发起移交要求队伍存在且没有进行中的移交，否则 ErrTransferPending；候选列表非空、无重复、全部是现有的非队长队员，任一不满足返回 ErrInvalidParty，数量超过 MaxCandidates 返回 ErrCandidateLimit；发起后状态为 offering、邀请冻结、当前候选人留空。
5. OfferNext 才发出下一次征询：没有进行中的移交返回 ErrNoTransfer；当前征询仍在窗口内返回 ErrOfferPending；每次只征询一位，窗口从开始 tick 到开始 tick 加 OfferWindowTicks，结束 tick 起视为到期。
6. 接受只能由当前被征询者发起，其他人返回 ErrNotCurrentCandidate；到达或超过窗口结束 tick 返回 ErrOfferExpired；成功后队长变成接受者，状态 transferred，结果 accepted，邀请解冻，再次接受返回 ErrNoTransfer。
7. 拒绝只能由当前被征询者发起；拒绝后清除当前征询，由下一次 OfferNext 征询后一位；最后一位拒绝后立即转 aborted，结果 all_declined，队长仍是原队长，邀请解冻。
8. 所有候选人都到期或被拒后移交收尾为 aborted，队长保持原队长；OfferNext 在窗口结束 tick 起跳过已到期候选人，任何时刻最多只有一位候选人处于征询中。
9. 移交期间新邀请返回 ErrInviteFrozen，已有非当前候选人退出不影响征询；既有队员的退出不受冻结限制。
10. 中止只对进行中的移交有效，重复中止返回同一记录，已完成的移交返回 ErrNoTransfer；队长变更、状态写入与邀请解冻在同一提交完成。
11. 原队长在移交过程中离线时，移交立即中止、邀请解冻、队长仍为原队长；离线队长重新上线不会自动恢复这次移交。
12. 当前被征询者在征询期间退出队伍时，其征询作废并从候选序列移除，剩余候选人的顺序保持不变；不能因此并行征询，也不能把退出者重新放回。

硬约束：征询严格串行，未收到当前候选人的结论前不得推进下一位；接受、拒绝、中止引起的队长变更与邀请解冻必须在同一临界区完成，并发接受只能有一个成功；征询窗口全部按逻辑 tick 计算，不读取墙钟，同一调用只用一个 tick；队员数、候选数与窗口长度受配置上限约束；快照保存队员顺序、离线标记、候选序列、当前征询与两个窗口 tick，恢复后不得出现并行征询，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

交付时把一次移交的候选人顺序、每次征询的起止 tick 与被拒或到期的记录按发生顺序列出，并写明全部拒绝后队长归属；所有用例通过，不得修改用例或按固定输入写死。

## 运行方式

```bash
go test ./...
```
