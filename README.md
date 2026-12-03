# batch57-go-safety-sys-18 / signal_domain_gate

模块路径：`gsb/batch57-go-safety-sys-18`
包名：`task`
实现文件：`signal_domain_gate.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-sys-18` 导入实现）

## 题面

隔离域内的进程持续收到来自域外的信号，编号与域内合法信号完全相同；目标进程标识被回收后，旧挂起信号投给了新进程；同一编号的挂起请求在结算时出现三条，实际只应有一条；域退出后仍有挂起项被结算。请在模块 gsb/batch57-go-safety-sys-18 的文件 signal_domain_gate.go 中实现包名 task、核心类型 SignalDomainGate 的域界信号闸门。

公开入口：
NewSignalDomainGate(cfg GateConfig) *SignalDomainGate
Config() GateConfig
SetNow(tick int64)
RegisterDomain(domainID string) (DomainState, error)
DomainStateOf(domainID string) (DomainState, bool)
RegisterProcess(processID, domainID string, startGeneration int64) (ProcessIdentity, error)
MarkDeliverable(processID string) (ProcessIdentity, error)
RemoveProcess(processID string) (ProcessIdentity, error)
SubmitSignal(requestID, senderID, targetID string, targetGeneration int64, signal int) (SignalRequest, error)
PendingSignals(targetID string) []SignalRequest
SettlePending(targetID string, targetGeneration int64) (SettleResult, error)
ExitDomain(domainID string) (DomainExit, error)
RequestStateOf(requestID string) (SignalRequest, bool)
Rejections() []RejectReason
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 域标识不得为空白，新域为活跃态；重复返回 ErrDomainExists，数量到顶返回 ErrDomainLimit；域退出后注册进程返回 ErrDomainExited。
2. 进程标识与启动代际共同构成身份，代际必须为正；同一标识在存活状态下重复登记返回 ErrProcessExists，存活进程数到顶返回 ErrProcessLimit；已退出的标识可以按更大的代际重新登记。
3. 新进程处于不可投递态，只有显式标记后才可投递；已移出域的进程不再有域归属，后续标记返回 ErrProcessState。
4. 信号只在发送者与目标同域时进入挂起集；跨域请求返回 ErrCrossDomain，既不进入挂起集也不占用挂起名额，并按 cross_domain 记入拒绝记录。
5. 投递请求必须携带目标当前启动代际，不一致返回 ErrStaleGeneration；目标以标识加代际确认，代际不符的请求不得进入挂起集。
6. 同一目标下同一信号编号只保留最早到达的一条，后到的记为合并并指向被保留的请求，保留项沿用首次到达的 tick 与序号；不同信号编号各自占一条，挂起条数到顶返回 ErrPendingLimit，已存在编号的合并不受上限影响。
7. 结算要求目标可投递、代际相符且域仍活跃；不满足分别返回 ErrTargetNotDeliverable、ErrStaleGeneration、ErrTargetExited，结算按到达顺序给出信号编号与请求标识，结算后不重复投递，空挂起时结算返回空结果且不报错。
8. 域退出把该域全部进程置为已退出，并把指向它们的所有挂起请求标记为墓碑，返回墓碑数与进程数；重复退出返回首次结果且不重复计数。
9. 标识回收后旧挂起项一律按墓碑丢弃，不得投给新代际进程，新代际进程只接受新请求；发送者与目标同域但目标已被移出域时按跨域拒绝并留审计。
10. 域退出与挂起结算互斥，同时发生时挂起项要么全部结算要么全部转墓碑，不得出现部分投递。
11. 拒绝记录按发生顺序追加，包含请求标识、目标标识、原因码与逻辑 tick；快照保存域、进程、请求与拒绝记录，恢复后墓碑不得复活、挂起顺序不得改变，损坏负载返回 ErrBadSnapshot 且现有内容不变。

硬约束：同一目标同一编号的挂起项保持唯一且按到达顺序结算；域退出与结算必须原子；所有判断只依赖逻辑 tick 与显式代际，不读系统时钟；进程身份只认标识加代际。交付时给出一次域退出前后的挂起清单：哪些请求转墓碑、哪些目标进程随之退出，两列逐条对齐，并说明回收标识后的新进程没有收到任何旧信号，拒绝记录按发生顺序排列。

## 运行方式

```bash
go test ./...
```
