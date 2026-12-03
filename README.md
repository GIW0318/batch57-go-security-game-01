# batch57-go-game-dev-13 / board_snapshot_freezer

模块路径：`gsb/batch57-go-game-dev-13`
包名：`task`
实现文件：`board_snapshot_freezer.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-13` 导入实现）

## 题面

赛季结算的奖励发放出现两次偏差：榜单在冻结之后仍被后来的提交改写，领奖时读到的名次与冻结时不同；同一名玩家在窗口内连续领取两次，两次都返回了金币；窗口结束后仍有人拿到奖励。请在模块 gsb/batch57-go-game-dev-13 的文件 board_snapshot_freezer.go 里实现包名 task、类型 BoardSnapshotFreezer 的榜单结算与领奖窗口，只用标准库，时间用逻辑 tick 表示，不读系统时钟。

关键方法签名：
NewBoardSnapshotFreezer(cfg BoardConfig) *BoardSnapshotFreezer
Config() BoardConfig
SetTick(tick int64) error
SubmitScore(playerID string, score int64) (BoardEntry, error)
Board() []BoardEntry
FreezeAt(snapshotID string, tick int64) (BoardSnapshot, error)
SnapshotOf(snapshotID string) (BoardSnapshot, bool)
RankOf(snapshotID, playerID string) (RankInfo, bool)
RewardOf(snapshotID, playerID string) (Reward, error)
Claim(snapshotID, playerID string) (ClaimRecord, error)
ClaimState(snapshotID, playerID string) (ClaimRecord, bool)
ExpireWindow(snapshotID string) (int, error)
Audit() []BoardAuditEvent
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 玩家标识非空，分数取 0 到 MaxScore；空值返回 ErrInvalidPlayer，越界返回 ErrInvalidScore，玩家数超过 MaxPlayers 返回 ErrPlayerLimit；同一玩家多次提交只保留最高分，提交次数照常累计。
2. 当前榜单按分数降序、同分按玩家标识升序排列，Board 每次返回稳定顺序；低于当前最高分的提交不改变分数。
3. 结算必须晚于提交：FreezeAt 的 tick 必须等于当前 tick，否则返回 ErrTickMismatch；快照标识非空且唯一，重复返回 ErrSnapshotExists，数量超过 MaxSnapshots 返回 ErrSnapshotLimit；奖励区间为空或未从名次 1 起连续覆盖返回 ErrConfig。
4. 冻结时按当前榜单产生名次快照，名次采用竞赛排名：同分共享同一名次，下一名次跳过被占用的位置；每个名次记录同分人数。
5. 冻结后的快照只读：RankOf 只查快照内名次；快照产生后新的提交只进入下一结算期的当前榜单，不回写任何已冻结名次。
6. 奖励按快照名次所在区间计算；同一名次有多人时，该区间金币由这些人平均，除不尽向上取整；名次超出最后一个区间的玩家没有奖励。
7. 领奖前检查窗口：快照处于 claiming 且当前 tick 小于 WindowEndTick 才允许；到期或已过期返回 ErrWindowClosed；窗口结束时刻等于冻结 tick 加 ClaimWindowTicks。
8. 领奖按玩家与快照幂等：同一玩家同一快照只能领取一次，第二次返回 ErrAlreadyClaimed；未进入快照的玩家返回 ErrNotRanked；成功领取记录领取 tick 与金币。
9. 全部有奖励的玩家领取完成后快照进入 settled；settled 后不再接受新的领取，重复领取仍返回 ErrAlreadyClaimed。
10. ExpireWindow 在当前 tick 达到窗口结束时刻后关闭快照并返回未领人数，重复调用返回 0 且状态不变；关窗不改写快照内名次，也不删除已领记录。
11. 同一玩家同一快照的并发领取只能成功一次，其余调用返回 ErrAlreadyClaimed，金币只发一次；领奖与关窗必须串行。
12. 快照覆盖当前榜单、所有结算快照与领取记录，恢复后名次、窗口与已领状态一致；损坏载荷返回 ErrBadSnapshot 且现有内容不变；冻结、领取与关窗写入递增序号的审计事件。

硬约束：冻结名次只读，领奖只读冻结快照；领取按玩家与快照幂等，并发只发一次；快照数量、玩家数量与分数取值都有上限，超出整次拒绝。

交付时给出冻结前后两张名次表：哪些玩家同分、同分区间每人分到多少金币、窗口关闭时还有几人未领。

## 运行方式

```bash
go test ./...
```
