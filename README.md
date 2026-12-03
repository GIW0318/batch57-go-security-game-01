# batch57-go-safety-net-19 / reset_budget_guard

模块路径：`gsb/batch57-go-safety-net-19`
包名：`task`
实现文件：`reset_budget_guard.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-net-19` 导入实现）

## 题面

一条连接在短时间内反复建流后立即重置，并发流上限形同虚设；进入受限后新流仍按原额度放行；惩罚解除时一次性清零，中间级别的门槛被跳过；关闭连接时未结算的流没有计入，另一条连接的级别却被带偏。请在模块 gsb/batch57-go-safety-net-19 的文件 reset_budget_guard.go 中实现包名 task、核心类型 ResetBudgetGuard 的流重置预算闸门。

公开入口：
NewResetBudgetGuard(cfg ResetConfig) (*ResetBudgetGuard, error)
Config() ResetConfig
RegisterConnection(connID string) (ConnState, error)
ConnStateOf(connID string) (ConnState, bool)
OpenStream(connID, streamID string) (StreamRecord, error)
CompleteStream(streamID string) (StreamRecord, error)
ResetStream(streamID string, progressedBytes int) (StreamRecord, error)
CloseConnection(connID string) (ConnState, error)
LevelOf(connID string) (PenaltyState, bool)
AdmitStream(connID string) (AdmitDecision, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置给出连接上限、重置预算、结算窗口长度、三档并发额度、解除门槛与最小推进字节；任一缺失、额度不递减或预算不小于窗口长度返回 ErrInvalidConfig。
2. 连接标识不得为空白，新连接处于正常档；重复返回 ErrConnExists，数量到顶返回 ErrConnLimit。
3. 流标识在模块内唯一；重复返回 ErrStreamExists，空白返回 ErrInvalidStream，未知连接返回 ErrConnNotFound，已关闭连接返回 ErrConnClosed。
4. 打开流时按当前级别的并发额度裁决：已开流数达到额度返回 ErrConcurrencyLimited；裁决入口只报告是否允许、当前级别、额度、已开流数与剩余额度，不改变状态。
5. 完成流按流标识结算一次：重复完成返回首次结论，已完成再重置或已重置再完成返回 ErrStreamState，未知流返回 ErrStreamNotFound。
6. 重置时已传输字节小于最小推进字节记为立即重置，否则为普通重置；两者都释放并发额度并计入重置总数，立即重置另计次数。
7. 结算窗口固定为最近若干条已结算流；窗口内立即重置条数超过重置预算时，级别加深一级，最多到受限档；普通重置与完成流只稀释窗口，不加深级别。
8. 三档并发额度依次递减且截至少为一；警告档与受限档只约束新流建立，已经建立的流仍可完成。
9. 每次完成计入连续完成数，达到解除门槛时级别回升一级并把连续完成数清零；任何一次重置把连续完成数清零；多级惩罚需要逐级满足门槛。
10. 解除门槛达成并回升一级之后再次出现立即重置，只要窗口内条数仍超过预算就重新加深一级；建流与重置在同一时刻到达时，二者在临界区内只能有一个先结算。
11. 关闭连接后不再允许建流，已开流数归零；未结算的流统一按立即重置计入该连接自身的计数，其他连接的级别与计数不受影响；重复关闭返回同一状态。
12. 快照保存连接级别、连续完成数、结算窗口与流状态；恢复后级别不得被清零、连续完成数保持，损坏负载返回 ErrBadSnapshot 且现有内容不变。

硬约束：并发额度按级别执行且只约束新流；窗口内立即重置条数超过预算才加深；解除必须逐级达到连续完成门槛；结算只发生一次，所有计数变更原子。交付时给出两条连接在即时重置风暴下的级别与额度对照：每条列出已结算流、立即重置数、当前级别、并发额度与剩余额度，并说明解除为何需要逐级完成。

## 运行方式

```bash
go test ./...
```
