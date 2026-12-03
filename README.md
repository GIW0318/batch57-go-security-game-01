# batch57-go-game-dev-12 / season_board_resetter

模块路径：`gsb/batch57-go-game-dev-12`
包名：`task`
实现文件：`season_board_resetter.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-12` 导入实现）

## 题面

赛季切换在两个分数相同的玩家身上出了偏差：旧榜里两人并列第二，新季却一个排第二、一个排第五；切换还被触发了两次，同一个两千四百分被折算两遍，落到一千三百五；关闭之后的赛季仍然收下了新的分数。同一份旧季榜单在前端两次刷新之间还出现了不同的名次顺序，导出的行数与页面上的行数也对不上。请在模块 `gsb/batch57-go-game-dev-12` 的文件 `season_board_resetter.go` 中实现包名 `task`、核心类型 `SeasonBoardResetter` 的赛季榜重置器，只使用标准库。

公开接口：
NewSeasonBoardResetter(cfg SeasonConfig) *SeasonBoardResetter
Config() SeasonConfig
OpenSeason(seasonID string, tick int64) (SeasonRecord, error)
SubmitScore(seasonID, playerID string, score int64, tick int64) (ScoreRecord, error)
CloseSeason(seasonID string, tick int64) (SeasonRecord, error)
FreezeBoard(seasonID string, tick int64) (BoardSnapshot, error)
CarryScore(seasonID, playerID string) (CarryResult, error)
RankTies(seasonID string) ([]BoardRow, error)
ResetSeason(seasonID, nextSeasonID string, tick int64) (SeasonRecord, error)
SeasonView(seasonID string) (SeasonRecord, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 赛季标识去掉首尾空白后不能为空且唯一；重复创建返回 ErrSeasonExists，赛季总数达到 MaxSeasons 返回 ErrSeasonLimit；新赛季为 active。
2. 只有 active 赛季接受分数，closed 与 reset 一律返回 ErrSeasonClosed；玩家标识为空返回 ErrInvalidPlayer，分数为负返回 ErrInvalidScore，新玩家超过 MaxPlayers 返回 ErrPlayerLimit。
3. 同一玩家重复提交以最后一次为准；带 tick 的写入按赛季单调，tick 回退返回 ErrTickRegression。
4. CloseSeason 把 active 转为 closed 并记录 ClosedTick；重复关闭返回同一记录与同一 ClosedTick；对 reset 赛季关闭返回 ErrSeasonClosed。
5. FreezeBoard 只允许 closed，active 返回 ErrNotClosed；冻结生成唯一快照标识与按名次排列的行，重复冻结返回同一快照且不再重算。
6. 名次按分数从高到低排列，同分按玩家标识字典序；同分玩家名次相同，名次等于分数严格更高的玩家数加一。
7. 折算规则只有一种解释：上季分数高于下限时，新季初始分为下限加上超出部分的一半并向下取整；上季分数不高于下限时，新季初始分直接取下限。折算只读冻结快照，不改动旧季分数。
8. CarryScore 要求已冻结，否则返回 ErrNotFrozen；玩家不在快照中返回 ErrPlayerNotFound。
9. ResetSeason 要求赛季 closed 且已冻结，按快照为所有玩家生成下一季初始分，把旧季置为 reset 并记录 NextSeasonID；旧季榜单与快照保留只读视图。
10. 重置幂等：对同一旧季与同一新季重复调用返回已存在的新季记录，不再次折算；旧季已重置但传入不同新季标识返回 ErrSeasonState；旧季未关闭返回 ErrSeasonState。
11. 关闭与重置是两个独立提交点，关闭后仍可补冻结；重置进行中到达的分数提交不得进入新季，也不得改动旧季快照。
12. 快照覆盖赛季状态、分数、冻结行与新旧链接；恢复后 RankTies 与 SeasonView 一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。冻结行的玩家数量必须等于关闭时的玩家数量。

硬约束：关闭与重置各自只能提交一次，重复调用必须幂等；折算只读上季冻结快照，从未被写入过两次；并列名次由玩家标识这个稳定键决定，不随遍历顺序变化；赛季总数与单季玩家数都有上限。

交付时给出同一玩家在旧季冻结快照、折算结果与新季榜单名次三处的位置，并说明重复重置前后新季分数为什么没有发生第二次变化。

## 运行方式

```bash
go test ./...
```
