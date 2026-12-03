# batch57-go-game-dev-24 / raid_lockout_warden

模块路径：`gsb/batch57-go-game-dev-24`
包名：`task`
实现文件：`raid_lockout_warden.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-24` 导入实现）

## 题面

团队副本的进度同时出现三种互斥错误：带着另一个进度标识的成员被放进同一团队，周期切换后旧击杀仍在计数，中途离队成员的进度被新团队覆盖。请在模块 gsb/batch57-go-game-dev-24 的文件 raid_lockout_warden.go 中实现包名 task、核心类型 RaidLockoutWarden 的团队副本进度锁定。

公开接口如下：
NewRaidLockoutWarden(cfg LockoutConfig) *RaidLockoutWarden
Config() LockoutConfig
CreateProgress(progressID string) (ProgressRecord, error)
BindMember(progressID, memberID string) (ProgressRecord, error)
LeaveMember(progressID, memberID string) (ProgressRecord, error)
RecordKill(progressID, bossID string) (ProgressRecord, error)
JoinCheck(progressID, memberID string) JoinResult
CycleRoll(progressID string) (ProgressRecord, error)
CurrentProgress(progressID string) (ProgressRecord, bool)
ProgressView(progressID string, cycleNo int) (ProgressRecord, bool)
Members(progressID string) []string
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 进度标识去除空白后不得为空，空白返回 ErrInvalidProgress，且全局唯一；新建周期号为 1、状态 fresh、击杀集为空；重复返回 ErrProgressExists，数量达到上限返回 ErrProgressLimit。
2. 成员标识去除空白后不得为空，空白返回 ErrInvalidMember；一个成员在同一时刻只绑定一个进度标识，绑定另一个进度返回 ErrProgressConflict，进度不存在返回 ErrProgressNotFound；重复绑定同一进度幂等返回原记录；在队成员数达到上限返回 ErrMemberLimit。
3. 击杀按首领标识记入当前周期，集合按标识升序；首领标识为空返回 ErrInvalidBoss，进度不存在返回 ErrProgressNotFound；记录成功后状态从 fresh 转 progressed；每周期首领数达到上限返回 ErrBossLimit。
4. CycleRoll 把当前周期封为 locked 只读并开启新周期：周期号加一、状态 fresh、击杀集清空、在队成员全部保留；返回新周期记录。
5. ProgressView 同时可查当前周期与历史周期：历史周期保留 locked 状态与完整击杀集，切换后旧周期不再接受击杀；周期号不存在返回 false；CurrentProgress 永远返回当前周期。
6. JoinCheck 只做判定不改状态：成员已绑定其他进度返回 progress_conflict，成员上限已满返回 member_limit，进度不存在返回 progress_not_found，其余返回 ok。
7. LeaveMember 只把成员移出在队名单，保留其原进度标识作为历史绑定，因此再加入其他进度仍返回 ErrProgressConflict；重复离开返回 ErrMemberNotFound。
8. 同一首领重复击杀只计一次，不产生第二条击杀记录；已离开的成员再次加入原进度时恢复原绑定，不再占用新的成员名额。
9. 同一进度内的绑定、离开、击杀与周期切换必须原子；并发记录不同首领的击杀不丢记录，最终击杀集按标识升序且数量正确。
10. 不同进度完全隔离：一个进度的击杀、成员与周期切换不影响另一个进度。历史周期视图与当前周期视图共用同一套只读口径，任何写入只落到当前周期。快照覆盖所有进度的当前周期、历史周期、成员绑定与离开标记，恢复后 CurrentProgress、ProgressView、Members 与快照前一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：击杀集与成员表都以标识去重并按升序返回，历史周期只读；周期切换、绑定与击杀在同一把锁内完成，切换前后不得出现半新半旧的周期记录；进度、成员、每周期首领三道数量上限分别判定，超限只拒绝新请求。

交付时给出两张周期视图：切换前周期的击杀列表与切换后新周期的空列表，外加中途离队成员在两个进度上的绑定判定；视图里的周期号、状态与集合必须与 ProgressView、JoinCheck 的返回逐项一致。

## 运行方式

在题包根目录执行：

```bash
go test ./...
```
