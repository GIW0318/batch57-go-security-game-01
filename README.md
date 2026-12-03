# batch57-go-game-dev-14 / auction_escrow_settler

模块路径：`gsb/batch57-go-game-dev-14`
包名：`task`
实现文件：`auction_escrow_settler.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-14` 导入实现）

## 题面

拍卖锤定后出现两笔结算：同一拍卖的成交金额被重复入账，物品归属被切了两次；前手被超出后冻结额没有同步解冻，最后一手流拍时返还总额又少于全部冻结额；同一出价者连续加价时，冻结的差额被当成全额重复扣减。请在模块 `gsb/batch57-go-game-dev-14` 的文件 `auction_escrow_settler.go` 中实现包名 `task`、核心类型 `AuctionEscrowSettler` 的拍卖托管结算器。

关键方法签名：
NewAuctionEscrowSettler(cfg EscrowConfig) *AuctionEscrowSettler
Config() EscrowConfig
AdvanceTick() uint64
Deposit(bidderID string, amount int64) error
BalanceOf(bidderID string) int64
FrozenOf(bidderID string) int64
List(auctionID, sellerID, itemID string, reserve int64) (Auction, error)
Bid(auctionID, bidderID string, amount int64) (BidResult, error)
Hammer(auctionID string) (Auction, error)
Settle(auctionID string) (Settlement, error)
VoidUnsold(auctionID string) (RefundResult, error)
AuctionOf(auctionID string) (Auction, bool)
SettlementOf(auctionID string) (Settlement, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 出价者账户先通过 Deposit 注入可用资金，标识空白返回 ErrInvalidBid，金额非正返回 ErrInvalidAmount；BalanceOf 与 FrozenOf 分别返回可用与冻结金额，未知账户为 0。
2. 挂拍要求拍卖标识、卖家标识与物品标识非空，底价非负，重复拍卖返回 ErrAuctionExists，数量到上限返回 ErrAuctionLimit；新拍卖为 listed，归属为卖家。
3. 出价只允许 listed 与 bidding 状态，锤定、结算或流拍后返回 ErrAuctionClosed；卖家自出价返回 ErrSelfBid，金额非正返回 ErrInvalidAmount，低于或等于当前最高价返回 ErrBidTooLow，余额不足返回 ErrInsufficientFunds，次数到上限返回 ErrBidLimit。
4. 首次成为最高价时冻结全额，被超出时同一提交内把前手的冻结额全额解冻回可用余额；新最高价与解冻前手要么都成功，要么都不生效。
5. 同一出价者连续加价时只补冻差额，累计冻结等于其最新出价额；这一差额规则与跨出价者解冻共用同一套记账。
6. 被拒绝的出价不得改变任何余额、冻结额、最高价与出价次数，拒绝路径不写入中间态；余额不足的判断只看可用余额，不看已冻结部分。
7. Hammer 只在 bidding 且有出价时允许；无出价返回 ErrNoBids，最高价低于底价返回 ErrReserveNotMet 并保持在 bidding，达到底价后进入 hammered，重复锤定返回原状态。
8. Settle 只在 hammered 状态执行，成交金额等于锤定最高价，物品归属切给最高出价者并把成交额记入卖家可用余额，买家对应冻结额扣减为零。
9. 同一拍卖结算幂等：重复结算返回同一结算序号与金额并标记已结算，卖家只入账一次，物品归属不再变化；结算按拍卖 tick 推进，不读系统时钟。
10. VoidUnsold 只允许 listed 或 bidding，流拍返还总额等于该拍卖全部冻结额，返还后所有出价者冻结额为零，拍卖进入 unsold。
11. 流拍终态后到达的出价按已关闭处理；锤定后到达的流拍请求返回 ErrAuctionState，不产生返还。
12. 快照覆盖拍卖状态、最高价、归属、账户余额、冻结额与结算记录；恢复后再次结算仍只入账一次，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：冻结与解冻在同一提交内成对完成、结算按拍卖号幂等且归属只切一次、流拍返还总额等于全部冻结额、tick 单调推进、所有金额只在可用与冻结之间移动。交付时请给出「连续出价」与「流拍」两条链路的余额、冻结额与返还额对照表，逐项守恒，不得修改测试或按固定输入写死。

## 运行方式

```bash
go test ./...
```
