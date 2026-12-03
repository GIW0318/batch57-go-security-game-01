# batch57-go-safety-net-02 / signed_counter_fanout

模块路径：`gsb/batch57-go-safety-net-02`
包名：`task`
实现文件：`signed_counter_fanout.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-net-02` 导入实现）

## 题面

同一份签名请求被分发到两个接收方之后，同一序号在两侧都被接受，审计里出现了两条消费记录指向同一签名；某个接收方重启后水位回到零，早先消费过的序号再次放行；区间耗尽后仍有迟到的序号被当成有效请求处理。请让签名请求的计数区间与本地水位重新变得可核对。

在模块 `gsb/batch57-go-safety-net-02` 的文件 `signed_counter_fanout.go` 中实现包名 `task`、核心类型 `SignedCounterFanout`，负责把一个签名请求拆成按接收方隔离的计数区间，并在接收侧维护单调水位与消费记录。公开方法签名如下：

NewSignedCounterFanout(cfg FanoutConfig) *SignedCounterFanout
Config() FanoutConfig
Issue(requestID string, total uint64, specs []RangeSpec) (Grant, error)
GrantOf(requestID string) (Grant, bool)
RangeOf(requestID, receiverID string) (RangeInfo, bool)
Consume(requestID, receiverID string, seq uint64) (ConsumeResult, error)
Watermark(requestID, receiverID string) (uint64, bool)
ConsumedCount(requestID, receiverID string) (int, bool)
ReturnRange(requestID, receiverID string) (RangeInfo, error)
Close(requestID string) (Grant, error)
Rejections(requestID string) []string
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 签发时一次性校验全部接收方区间：任一区间起点为零、终点小于起点或越过请求总量，整次签发失败，不留下半个区间；请求标识空白返回 ErrInvalidRequest。
2. 接收方标识不得为空且在同一请求内唯一，为空返回 ErrInvalidReceiver，重复返回 ErrDuplicateReceiver；区间与区间不得重叠，重叠时整次签发返回 ErrRangeOverlap。
3. 请求总量与接收方数量受配置上限约束，超限分别返回 ErrCounterLimit 与 ErrReceiverLimit；同一请求标识重复签发返回 ErrRequestExists。
4. 区间之间允许存在未分配空洞，空洞不得被后续请求复用，也不得转给其它接收方。
5. 消费只接受落在该接收方自己区间内的序号；越界序号返回 Accepted 为假、原因为 out_of_range，水位不变并记入拒绝记录。
6. 水位单调不回退：序号等于当前水位按幂等重复处理，返回 Accepted 为真且 Duplicate 为真，不增加消费计数；序号低于水位按重放拒绝，原因 below_watermark。
7. 序号高于水位且落在区间内时接受，水位推进到该序号，消费计数加一；水位到达区间终点时区间状态变为 exhausted，未到终点为 partial。
8. 同一接收方对同一序号并发提交两次只计一次消费，另一次按重复返回。
9. 归还未消费尾部把该区间置为 closed，之后消费返回 ErrRangeClosed，水位与已消费计数仍可查询；重复归还返回 ErrRangeClosed。
10. 区间耗尽后仍可归还或关闭，归还只影响未消费尾部，耗尽状态不得回退为 partial。
11. 关闭请求把所有区间置为 closed，关闭后的消费返回 ErrRequestClosed；关闭是幂等的，重复关闭返回同一份已关闭凭据。
12. 快照保存每个接收方的区间边界、水位、消费计数、区间状态与拒绝记录，恢复必须原子生效；损坏载荷返回 ErrBadSnapshot，现有请求与水位不变。

硬约束：签发要么全部区间成立要么全部不成立；消费与水位推进在同一临界区内完成，同一序号只允许一次有效消费；水位只增不减；请求总量与接收方数量受上限约束；恢复后低于恢复水位的序号一律拒绝，未完成的消费不另行补偿。

交回实现时，请给出同一请求在两个接收方上的水位与消费计数对照，越界与低于水位的序号必须能被逐一指出；`go test ./...` 应全部通过，不得修改用例、跳过检查或按固定输入写死。

## 运行方式

```bash
go test ./...
```
