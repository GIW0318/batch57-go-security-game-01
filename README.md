# batch57-go-game-dev-15 / bid_increment_ladder

模块路径：`gsb/batch57-go-game-dev-15`
包名：`task`
实现文件：`bid_increment_ladder.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-15` 导入实现）

## 题面

游戏内拍卖行拍品结算在末刻连续出价后一直关不掉：同一拍品的结算帧被一次次往后推，出价记录里还出现了低于最小加价的成交价，当前金币价被后来的低价覆盖；关闭之后仍有出价进入并改写领先者。请在模块 gsb/batch57-go-game-dev-15 的文件 bid_increment_ladder.go 里实现包名 task、核心类型 BidIncrementLadder 的加价阶梯与末刻延时判定，所有时间都用拍卖 tick 表示，不读取真实时钟。

关键方法签名：
NewBidIncrementLadder(cfg LadderConfig) *BidIncrementLadder
Config() LadderConfig
AdvanceTick(ticks int64) int64
OpenLot(lotID string, startPrice, durationTicks int64) (LotState, error)
SetLadder(lotID string, rungList []LadderRung) error
MinIncrement(lotID string) (int64, error)
PlaceBid(lotID, bidderID string, amount int64) (BidRecord, error)
ExtendOnce(lotID string) (LotState, error)
CloseLot(lotID string) (LotState, error)
LotStateOf(lotID string) (LotState, bool)
BidLog(lotID string) []BidRecord
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 开拍标识去空白后非空且唯一，起拍价为正，持续 tick 在 1 到配置上限之间；空白、重复、非法价格、越界时长分别返回 ErrInvalidLot、ErrLotExists、ErrInvalidPrice、ErrInvalidLot，拍品数到上限返回 ErrLotLimit。新拍品为 open，当前价等于起拍价，领先者为空，结算 tick 为开拍 tick 加持续 tick，延时标记未用。
2. 加价阶梯由若干档组成，每档给出起始价与增量；第一档起始价必须为 0，起始价严格递增，增量为正，档数不超过配置上限，否则 ErrInvalidLadder。阶梯只允许在首次出价前设置，首次出价之后无论是否被接受，再设置都返回 ErrLotState。
3. 最小加价按当前价所处的最高起始价档取值：档为 0 增 10、1000 增 50 时，当前价 999 的最小加价是 10，当前价 1000 的是 50。查询不存在的拍品返回 ErrLotNotFound。
4. 出价先过阶梯校验再改状态：被接受的出价不得低于当前价加最小加价，写入当前价与领先者；低于阶梯、已关闭、名额已满分别以 below_increment、lot_closed、bid_budget 原因码拒绝，返回被拒记录且不改变当前价、领先者与名额。拒绝不是错误，未知拍品、空白出价者、非正金额才返回 ErrLotNotFound、ErrInvalidBidder、ErrInvalidPrice。
5. 每笔出价都进入出价序，序号从 1 开始按拍品单调递增，记录 tick、金额、是否接受与原因码；BidLog 按序号返回副本，外部修改不影响内部记录。
6. 末刻窗口为结算 tick 之前的固定 tick 数；只有最近一笔被接受的出价落在末刻窗口内且延时标记未用时，ExtendOnce 才把结算 tick 增加固定延时量并置位标记，其余情形返回 ErrLotState 且结算 tick 不变。延时只生效一次，重复调用一律 ErrLotState；延时窗口内没有新的被接受出价时，结算 tick 保持在已延长的值，不回到原值。
7. 关闭只允许在拍卖 tick 到达或超过结算 tick 时进行，提前调用返回 ErrLotState；关闭后拍品为 closed，重复关闭幂等返回同一状态。关闭后的出价只写一条 lot_closed 拒绝记录，不改当前价与领先者。
8. 状态只按 open、extended、closed 迁移；ExtendOnce 成功把 open 推进到 extended，关闭从 open 或 extended 进入 closed，closed 为终态，不得回到出价阶段。
9. 所有判定只依赖拍卖 tick 与模块内状态；AdvanceTick 接收正数推进 tick 并返回新值，零或负数不改变 tick 与拍品状态。
10. 配置里的拍品数、单拍品接受出价数、阶梯档数、末刻窗口、延时量与持续上限构造后固定；Config 返回副本。
11. 同一拍品的并发出价串行裁决：同时提交同一金额只能有一个被接受，其余按低于阶梯拒绝，当前价等于该金额，出价序无重复序号。
12. 快照覆盖 tick、拍品状态、阶梯、延时标记与出价序；恢复整体生效或整体不变，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：出价裁决与状态迁移必须原子，同一拍品只有一个领先者；名额只统计被接受的出价，被拒的出价不占名额；延时只允许一次，结算 tick 单调不减；结果由 tick 与输入唯一确定。交回时给出末刻连续出价前后的结算 tick 对照、被拒出价的原因码清单，以及并发提交后当前价与接受条数。

## 运行方式

```bash
go test ./...
```
