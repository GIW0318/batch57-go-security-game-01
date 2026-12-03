# batch57-go-game-dev-04 / match_pool_widener

模块路径：`gsb/batch57-go-game-dev-04`
包名：`task`
实现文件：`match_pool_widener.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-04` 导入实现）

## 题面

赛季初的组队匹配出现两类异常：等待 5 个 tick 的条目窗口只放宽了 3 档，另一个条目在一个 tick 内直接跳了两档；池子满员后新队伍仍被塞进池里，导致最早等待的一对始终配不上；已经取消的条目又被配进对局。请在模块 `gsb/batch57-go-game-dev-04` 的文件 `match_pool_widener.go` 中实现包名 `task`、核心类型 `MatchPoolWidener` 的匹配池窗口放宽与配对。

公开方法签名：
NewMatchPoolWidener(cfg MatchConfig) *MatchPoolWidener
Config() MatchConfig
AddEntry(entryID, teamID string, partySize, mmr int, tick int64) (PoolEntry, error)
Advance(tick int64) (int, error)
WindowFor(entryID string) (int, bool)
Pair(tick int64) (MatchPair, error)
Confirm(matchID string) (MatchPair, error)
Release(matchID string, tick int64) ([]PoolEntry, error)
Cancel(entryID string) (PoolEntry, error)
Expire(tick int64) (int, error)
Entry(entryID string) (PoolEntry, bool)
MatchState(matchID string) (MatchPair, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 入池要求条目标识与队伍标识非空，队伍人数在 1 到对局人数之间；空白与越界都返回 ErrInvalidEntry；条目标识全局唯一，重复返回 ErrEntryExists；刻度早于当前刻度返回 ErrTickOrder。
2. 池上限按仍在等待或已预留的条目数计；达到上限后入池返回 ErrPoolFull，池内计数不变，被拒条目不得留下记录，也不占用任何计数。已取消、已过期、已配对的条目不再占用池位。
3. 窗口按“基础窗口 + 窗口阶 × 每阶增量”计算，并封顶在最大窗口；窗口阶从 0 开始，只在等待期间推进，每等待一个 tick 只放宽一档，阶数只增不减，入池当个 tick 不算等待。
4. 推进刻度只影响等待中的条目；刻度相同返回 0；刻度回退返回 ErrTickOrder 且任何条目的阶数都不变。
5. 配对只在等待条目之间进行，双方人数之和必须正好等于对局人数，人数超过或不足都不算互补；双方 MMR 差不得超过两个窗口中较小的一个。
6. 一次 Pair 只产生一对，取 MMR 差最小的一对；差相同时取等待更久的一对，也就是入池刻度更小的一对；再相同则按条目标识字典序取较小的一对。等待更久只比较入池刻度，刻度相同才比较标识；同一 tick 内已预留或已配对条目不得重复参与。
7. 配对成功后双方进入 reserved 并记录对局标识；窗口阶在预留期间保持不变；没有满足条件的组合返回 ErrNoMatch，不改变任何条目状态。
8. Confirm 把 reserved 对局置为 confirmed，双方条目进入 paired；重复确认返回同一条记录；已释放的对局返回 ErrMatchState。
9. Release 只对 reserved 对局生效，双方回到 waiting、清空对局标识，但保留窗口阶与入池刻度；释放后同一对可以再次配对。刻度回退返回 ErrTickOrder。
10. Cancel 只对 waiting 条目生效，置为 cancelled；重复取消返回同一条记录；reserved、paired、expired 条目取消返回 ErrEntryState；已取消条目不再参与配对。
11. Expire 把等待超过等待预算的条目置为 expired 并返回数量；reserved 条目不受影响；刻度回退返回 ErrTickOrder。
12. 快照覆盖全部条目、对局与当前刻度；恢复后阶数、对局状态与配对关系必须一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：窗口阶按 tick 逐档推进且只增不减；池上限与配对结果确定；一次配对只取差最小且人数正好互补的一对；所有推进用逻辑 tick，不读系统时钟。交付时给出同一批条目在三个连续 tick 上的窗口阶与最终配对结果，逐 tick 对得上。

## 运行方式

```bash
go test ./...
```
