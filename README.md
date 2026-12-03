# batch57-go-safety-net-09 / icmp_error_correlator

模块路径：`gsb/batch57-go-safety-net-09`
包名：`task`
实现文件：`icmp_error_correlator.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-net-09` 导入实现）

## 题面

一台主机的差错处理把别人的连接关掉了。伪造的差错报文只带了本机端口，没有引用到任何已发送的报文，处理侧仍按猜测把连接置为关闭；同一份差错被重复投递后又被算了一次，连接状态被反复改写；预算耗尽后新到的差错仍在改变流状态，丢弃计数也没有增加。请在模块 gsb/batch57-go-safety-net-09 的文件 icmp_error_correlator.go 中实现包名 task、核心类型 IcmpErrorCorrelator 的差错关联。

关键方法签名：
NewIcmpErrorCorrelator(cfg CorrelatorConfig) *IcmpErrorCorrelator
Config() CorrelatorConfig
SetNow(now time.Time)
RegisterFlow(flowID string, localPort int, peerAddr string) (FlowRecord, error)
RecordSend(flowID string, sendNumber, payloadLen int) (FlowRecord, error)
SendWindow(flowID string) ([]SendRecord, error)
ReceiveReport(report ErrorReport) (Decision, error)
FlowOf(flowID string) (FlowRecord, bool)
Flows() []FlowRecord
DiscardedCount() int
BudgetUsage() (int, int)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 流按标识登记，本地端口取 1 到 65535、对端地址非空，否则返回 ErrInvalidFlow；重复标识返回 ErrFlowExists，流数达到配置上限返回 ErrFlowLimit。
2. 发送记录按流保存发送编号与载荷长度，编号从 1 开始，非正编号或负载荷长度返回 ErrInvalidSend；同编号重复记录只保留一条并以最后一次为准；对不存在的流记录发送或查询窗口返回 ErrFlowNotFound。
3. 每条流只保留最近的若干条发送记录，超过配置窗口时先丢弃编号最小的那条；关联只认保留记录的编号区间，闭区间两端都算命中。
4. 差错报文必须带类别、来源地址、流标识、引用发送编号与非负的引用可用字节数；类别常量只认 ErrorUnreachable 与 ErrorFragmentation 两种，字段不合法返回 ErrInvalidReport。
5. 处理顺序固定：先按引用摘要去重，再检查预算窗口，再看引用长度，然后看流是否存在、是否已关闭，最后看引用编号是否落在保留区间。
6. 同一差错按引用摘要只处理一次，重复到达返回 duplicate，不再消耗预算、不改变流状态，也不增加丢弃计数。
7. 预算按固定时间窗统计，窗口内已处理的差错数达到上限后，新差错返回 budget_exhausted，流状态不变，只增加丢弃计数；时间窗推进后预算重新可用。
8. 引用可用字节数小于配置下限时直接丢弃并返回 quote_too_short，不得按残缺字段猜测关联；可用字节数正好等于下限时按正常关联处理。
9. 关联成功才改变流状态：不可达把流置为已关闭并记录关闭时刻，分片需要把流置为软差错且不关闭；每条流可以先软差错再被不可达关闭，已关闭的流再收到差错只记丢弃、不得复活。
10. 快照覆盖流、发送记录、已判定摘要与预算窗口；恢复后重复报文仍判为 duplicate、预算用量一致；载荷损坏返回 ErrBadSnapshot 且现有内容不变。

硬约束：同一差错只应用一次，处理顺序不得颠倒；每条流的发送记录条数、全局流数与单位时间窗内的处理数都有上限；预算耗尽或引用残缺时只能丢弃，不能改写流状态；快照必须同时保存去重摘要与预算窗口。交付时把同一份差错两次投递、一次短引用、一次超预算的四条判定并排列出，每行的理由、流状态、预算用量与丢弃计数要前后对得上；再给出预算窗口推进前后的一行对照。

## 运行方式

```bash
go test ./...
```
