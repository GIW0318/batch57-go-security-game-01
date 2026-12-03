# batch57-go-safety-net-10 / neighbor_claim_guard

模块路径：`gsb/batch57-go-safety-net-10`
包名：`task`
实现文件：`neighbor_claim_guard.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-net-10` 导入实现）

## 题面

同一交换域内，一个邻居地址在两条接入链路之间来回漂移：先到的链路已经拿到生效绑定，后到的链路却把绑定改成了自己，转发面随即把报文送到错误端口；地址进入防护时段后仍有报文被转发；邻居表重启恢复后，已经释放的地址又带着旧绑定回来。请在模块 gsb/batch57-go-safety-net-10 的文件 neighbor_claim_guard.go 里实现包名 task、核心类型 NeighborClaimGuard 的地址声明守卫，用内存状态机建模，不接真实网络。

公开接口：
NewNeighborClaimGuard(cfg GuardConfig) *NeighborClaimGuard
Config() GuardConfig
SetNow(now time.Time)
SubmitClaim(claimID, address, linkID string, seq int, proxied bool) (Claim, error)
ConfirmClaim(claimID string) (Claim, error)
ReportConflict(address, challengerLinkID string) (ConflictRecord, error)
AddressStateOf(address string) (AddressState, bool)
BindingOf(address string) (Binding, bool)
RevokeClaim(claimID string) (Claim, error)
ReleaseAddress(address string) (AddressState, error)
Conflicts() []ConflictRecord
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 声明标识、地址与链路标识都必须非空白，声明序号必须为正；同一标识只有内容完全一致时才按幂等返回原记录，否则返回 ErrClaimExists；同一地址下序号重复返回 ErrStaleClaim；声明条数超过 MaxClaims 返回 ErrClaimLimit。
2. 声明先进入 submitted；确认只对 submitted 生效，已撤销或已冲突返回 ErrClaimState，未知声明返回 ErrClaimNotFound。
3. 地址没有生效绑定时，首个确认把声明置为 confirmed、绑定置为 effective，地址进入 claimed，Forwarding 与 Answering 同时为真；同一声明重复确认返回首次确认时刻，不产生第二个时间戳。
4. 同一地址已有生效绑定时，另一条声明的确认转冲突：该声明变为 conflicted 并返回 ErrAddressConflict，地址进入 protected，Forwarding 转假、Answering 保持真，原绑定转 lapsed，地址状态的 ConflictLinks 追加挑战链路，并留下冲突记录。
5. 同地址还有序号更小的 submitted 声明时，确认较大序号的声明返回 ErrClaimOrder 且不改状态；按序号从小到大确认是唯一合法推进顺序。
6. 防护窗口内任何确认或释放都返回 ErrAddressProtected，声明保持 submitted；窗口长度由 ProtectionWindow 给出，窗口截止点写入地址状态。
7. ReportConflict 只对已有生效绑定的地址有效：地址未知返回 ErrAddressNotFound，没有生效绑定返回 ErrAddressIdle，挑战链路为空或与当前链路相同返回 ErrInvalidConflict；成功上报后地址进入 protected，原绑定转 lapsed。
8. 声明状态为 submitted、confirmed、conflicted、revoked，地址状态为 free、claimed、protected、released，绑定状态为 effective、lapsed；非法迁移一律返回错误且不产生副作用。
9. 撤销是幂等的：首次撤销写入 RevokedAt，重复撤销返回同一记录与同一时刻；撤销生效绑定会把地址置为 released、绑定转 lapsed；未知声明返回 ErrClaimNotFound。
10. ReleaseAddress 对已经出现的地址有效，重复释放幂等；防护窗口内释放返回 ErrAddressProtected；释放后地址为 released、没有生效绑定，可以重新被声明。
11. 同一地址的上行与下行声明可能先后到达，裁决只看声明序号而不看到达先后，迟到的小序号声明不得抢占已经生效的绑定；代理声明单独携带代理标记，普通声明不得抹掉当前绑定或冲突记录里的代理标记。
12. 防护窗口结束后的重新声明必须按新声明的序号重新裁决，不得把窗口之前的旧绑定直接恢复；Conflicts 按上报先后稳定返回，快照保留声明、绑定、地址、冲突与当前时刻，损坏载荷返回 ErrBadSnapshot 且不改动现有状态。

硬约束：确认与绑定改写必须原子，同一地址任何时刻最多一个生效绑定，同一地址的并发确认只能有一个胜出；声明序号在同一地址内唯一；防护窗口内的地址只应答不转发。交付时给出同一地址两次声明、一次冲突与一次释放的完整迁移，并让每个地址的生效链路与冲突链路逐条对得上。

## 运行方式

```bash
go test ./...
```
