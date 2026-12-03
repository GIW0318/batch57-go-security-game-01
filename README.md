# batch57-go-safety-net-11 / dhcp_address_lease

模块路径：`gsb/batch57-go-safety-net-11`
包名：`task`
实现文件：`dhcp_address_lease.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-net-11` 导入实现）

## 题面

地址池在半小时内把同一个地址租给了两台终端，冲突探测命中的地址下一轮又被发放出去；更严重的是，续期请求没有延长到期时刻，却把首次绑定时刻改成了最近一次续期。排查发现，租约只按地址索引，终端标识没有唯一约束，隔离区只是一个计数。请在模块 gsb/batch57-go-safety-net-11 的文件 dhcp_address_lease.go 里实现包名 task、核心类型 DhcpAddressLease 的地址租约管理。租约从已提议进入已绑定，再进入续期中，最终到期或释放；地址从可用进入已提议、已绑定、隔离中，隔离结束回到可用。

关键方法签名：
NewDhcpAddressLease(cfg LeaseConfig) *DhcpAddressLease
Config() LeaseConfig
SetNow(now time.Time)
RegisterPool(poolID string, addresses []string) (PoolState, error)
Offer(poolID, clientID, requestedIP string, ttl time.Duration) (Lease, error)
Bind(leaseID string) (Lease, error)
Renew(leaseID string, ttl time.Duration) (Lease, error)
Release(leaseID string) (Lease, error)
MarkConflict(address string) (QuarantineRecord, error)
Quarantined() []QuarantineRecord
LeaseOf(clientID string) (Lease, bool)
PoolUsage(poolID string) (PoolState, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 地址池标识唯一，地址必须是合法 IPv4 且全局不重复；池数量与单池地址数量有上限，空池、重复池、重复地址分别返回错误。
2. 终端标识是租约归属的唯一依据：同一终端已有未到期租约时再次申请直接返回原租约，不新增地址、不改首次绑定时刻；终端换了标识再次申请视为新终端，原租约继续占用原地址直到释放或到期。
3. 未指定地址时按数值最小的空闲地址发放；指定地址必须在池内且可发放，已被占用、已隔离或不在池内返回 ErrAddressUnavailable，格式非法返回 ErrInvalidAddress。
4. 租约从 offered 进入 bound 并记录首次绑定时刻；重复绑定返回同一记录，首次绑定时刻不变；已释放、已过期或已冲突的租约不能再绑定。
5. 续期只允许 bound 或 renewing 租约，续期把到期时刻推到当前时刻加新时长，首次绑定时刻保持不变；租约在到期时刻本身即视为已过期，此时续期返回 ErrLeaseExpired。
6. 释放把地址归还池并记录释放时刻，重复释放返回首次记录；释放后该终端可以重新申请并获得新的租约。
7. 冲突地址进入隔离区，隔离中的地址不计入可发放量，指定或自动发放都不会选中；对已绑定地址标记冲突时该租约立即失效并释放地址。
8. 隔离策略的时长从标记时刻起算，到期后地址自动回到可用，重复标记同一地址返回首次记录且不延长隔离；隔离记录按地址稳定排序。
9. 到期租约不得复活：到期后终端查询不到租约，地址回到可发放；快照恢复后按当前时刻重新判定，不能把已到期租约重新激活。
10. 并发申请同一地址只有一个终端成功；快照覆盖池、租约与隔离区，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：同一终端标识在同一时刻只能持有一份有效租约，占用与释放必须原子完成；申请按终端标识幂等；隔离中的地址不参与发放且池用量受上限约束；快照恢复不得改写首次绑定时刻。把同一终端重复申请前后的租约表与冲突地址从标记到再次可发放的池用量表一起交回，两表按地址对齐。

## 运行方式

```bash
go test ./...
```
