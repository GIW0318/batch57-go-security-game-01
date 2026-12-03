# batch57-go-safety-net-03 / forwarded_hop_chain

模块路径：`gsb/batch57-go-safety-net-03`
包名：`task`
实现文件：`forwarded_hop_chain.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-net-03` 导入实现）

## 题面

入站请求的转发链在网关侧被判定成了两种结果：同一批请求里，有的取到了最左侧地址并被当成真实发起方，有的在中间一跳被改动后仍沿用了尾部地址；网关重启后，原本已定界的会话归属又被后来登记的密钥改写成另一跳。请在模块 `gsb/batch57-go-safety-net-03` 的文件 `forwarded_hop_chain.go` 内实现包名 `task`、核心类型 `ForwardedHopChain` 的转发链定界器：从直连对端开始逐跳回溯验签，遇到第一条无法验证的记录就停在那里，把它与它左侧的记录全部丢弃，发起方地址只取最深一条已验证记录里 for 指向的那一跳。

关键方法签名：
NewForwardedHopChain(limits ChainLimits) *ForwardedHopChain
Limits() ChainLimits
RegisterKey(key HopKey) error
RetireKey(node string, generation int) error
SignHop(key HopKey, rec HopRecord) (string, error)
ParseChain(headers []string) (ChainOutcome, error)
ClientAddr() (string, bool)
TrustedHops() int
Boundary() (int, string)
Verdicts() []HopVerdict
Stats() ChainStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 记录按头出现顺序从左到右拼接，最右一条由直连对端写入；记录以逗号分隔，字段以分号分隔，for、by、proto、gen、sig 缺一不可，其余参数一律忽略。
2. 验签从最右一条开始向左推进；by 与右邻记录相同视为中间设备合并或重排，立即在该记录处截断，签名不符与密钥未登记也在该记录处截断。
3. 截断位置右侧为可信后缀，左侧全部丢弃；可信跳数只数后缀长度，边界返回后缀左邻的序号，整链可信时为 -1；逐跳结论按链序给出每条记录是否可信与原因，被丢弃的记录原因为 discarded。
4. 发起方地址取最深一条可信记录的 for：去端口、IPv6 压缩小写、IPv4 映射的 IPv6 归一到 IPv4；该值无法解析时仍确认可信跳数，但地址留空，本次结果不可用于访问判定。
5. 记录总数超过 MaxHops 时整链判为不可信：可信跳数为 0、地址为空、边界为 -1、原因为 hop_budget_exceeded；空头或全空白段返回 ErrInvalidChain 且不改动上次结果。
6. proto 只接受 http 与 https，gen 必须是正整数，for 与 by 去空白后不得为空，任一不满足按字段缺失在该记录截断。
7. 注册密钥以节点加代际为唯一键：空白节点、非正代际、空白密钥返回 ErrInvalidKey；低于该节点已登记最高代际返回 ErrKeyGeneration；密钥总数超过 MaxKeys 返回 ErrKeyLimit。
8. 同节点同代际重复登记，密钥相同视为幂等成功、密钥不同返回 ErrInvalidKey；退订已登记代际后该代际的记录不再可信，退订不存在的代际返回 ErrUnknownKey。
9. 签名入口用已登记密钥对记录签名并返回小写十六进制字符串；未登记密钥返回 ErrUnknownKey，签名不写回入参。
10. 解析、登记与退订必须串行，并发解析同一组头得到完全相同的可信跳数、边界与地址。
11. 快照保留密钥表、每节点最高代际、上次定界结果与统计；恢复是原子替换，损坏载荷返回 ErrBadSnapshot 且现有状态不变；之后再登记的代际不得追溯改写已定界结果。
12. 统计累计解析次数、整链拒绝次数与被丢弃记录数；同一请求带多份转发头时必须按声明顺序拼接后统一验签。

硬约束：验签顺序严格从直连对端向前，截断后右侧不得被采信；跳数与密钥数分别受 MaxHops 与 MaxKeys 限制；快照恢复后密钥代际与上次定界结果必须一致；多份头的拼接顺序固定。

## 运行方式

```bash
go test ./...
```
