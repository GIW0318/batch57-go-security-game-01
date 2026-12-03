# batch57-go-game-dev-23 / instance_lease_warden

模块路径：`gsb/batch57-go-game-dev-23`
包名：`task`
实现文件：`instance_lease_warden.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-23` 导入实现）

## 题面

副本存活期在回收前后出现了两种相反的错账：一个已经空闲到待回收的副本仍在接纳新成员，另一个副本被延长了两次，剩余 tick 被重置成两份预算；更糟的是，某个副本号被回收后又被重新开启，旧成员凭原记录仍能进入。请在模块 gsb/batch57-go-game-dev-23 的文件 instance_lease_warden.go 中实现包名 task、核心类型 InstanceLeaseWarden 的副本存活期管理，存活期只按逻辑 tick 计算。

公开接口如下：
NewInstanceLeaseWarden(cfg LeaseConfig) *InstanceLeaseWarden
Config() LeaseConfig
OpenInstance(instanceID string) (LeaseRecord, error)
EnterMember(instanceID, memberID string) (LeaseRecord, error)
LeaveMember(instanceID, memberID string) (LeaseRecord, error)
TouchActivity(instanceID, memberID string) (LeaseRecord, error)
AdvanceTick() uint64
ExtendOnce(instanceID string) (LeaseRecord, error)
Reclaim(instanceID string) (LeaseRecord, error)
StateOf(instanceID string) (LeaseRecord, bool)
ListExpiring() []LeaseRecord
Tick() uint64
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 副本标识去除首尾空白后不得为空，空白返回 ErrInvalidInstance；开启成功为 active，剩余 tick 等于空闲预算，记录开启 tick 与空成员表；重复开启未回收副本返回 ErrInstanceExists，记录数达到上限返回 ErrInstanceLimit。
2. 已回收的副本号是墓标：再开启返回 ErrInstanceReclaimed；StateOf 仍能查到回收记录与回收时刻，不能借新开启把旧成员带回来，回收记录也不会被恢复成 active。
3. 成员标识不得为空且在同一副本内唯一，空白返回 ErrInvalidMember；只有 active 能接纳新成员，待回收返回 ErrLeaseExpiring，已回收返回 ErrLeaseReclaimed；成员数达到上限返回 ErrMemberLimit；成员列表按标识升序返回。
4. 进入副本本身不续期，只有队内活动才重置剩余 tick；全员离开后立即重进同样不算活动，副本仍按原来的剩余 tick 继续倒计。
5. TouchActivity 只接受当前在该副本内的成员，非成员返回 ErrMemberNotFound，副本不存在返回 ErrInstanceNotFound；成功把剩余 tick 重置为完整空闲预算而不是累加；待回收状态返回 ErrLeaseExpiring。
6. LeaveMember 把成员移出成员表，重复离开返回 ErrMemberNotFound；离开不改变剩余 tick，也不改变副本状态。
7. AdvanceTick 推进一个逻辑 tick 并返回新 tick 值，所有存活副本各扣一格：active 扣到零转入 expiring，剩余改为延长窗口长度；expiring 扣到零转入 reclaimed，写入回收 tick，剩余归零。
8. ExtendOnce 只允许在 expiring 且从未延长过时使用：回到 active，剩余重置为完整空闲预算，扩展标记置真；第二次延长返回 ErrExtendUsed，active 状态调用返回 ErrLeaseState。
9. Reclaim 幂等：已回收再调用返回同一记录与同一回收时刻，不报错；active 或 expiring 手动回收立即转 reclaimed，回收时成员表原样保留只读，任何进入请求都按已回收拒绝。
10. ListExpiring 只列 expiring 记录，按副本标识升序，active 与 reclaimed 都不出现。
11. 快照包含全局 tick、每个副本的状态、剩余 tick、成员、扩展标记与开启、待回收、回收三个时刻；恢复后 StateOf、ListExpiring、Tick 与快照前一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：存活期与延长窗口都以逻辑 tick 计，不读系统时钟；副本上限、成员上限与一次延长合并为三道预算，超限只拒绝新请求、不驱逐已有记录；回收后的副本号必须被墓标挡住；同一副本的进入、离开、续期、延长与回收在并发下必须原子，ListExpiring 与快照只能看到完整状态。

交付时把三个副本的 tick 记录并排给出：各自在第几 tick 进入待回收、是否用过延长、在第几 tick 变成已回收；三条记录与 StateOf 的最终记录必须逐项对得上。

## 运行方式

在题包根目录执行：

```bash
go test ./...
```
