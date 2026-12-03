# batch57-go-safety-sys-09 / ptrace_scope_guard

模块路径：`gsb/batch57-go-safety-sys-09`
包名：`task`
实现文件：`ptrace_scope_guard.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-sys-09` 导入实现）

## 题面

同一台主机上，普通用户的进程挂到了另一个用户的进程下面，调试附加请求仍然被放行；一个目标在层级检查与附加落地之间被改挂到别的父进程，判定却按改挂后的新父链重新算过；同一张一次性授权先后被两个目标核销，第二次既没有拒绝也没有留下记录。模块 `gsb/batch57-go-safety-sys-09` 的文件 `ptrace_scope_guard.go`（包名 `task`，核心类型 `PtraceScopeGuard`）负责把调试附加收回权限边界内，只用标准库。

公开接口：
NewPtraceScopeGuard(cfg ScopeConfig) *PtraceScopeGuard
Config() ScopeConfig
RegisterProcess(procID, userID, parentID string) (ProcessState, error)
ReparentProcess(procID, newParentID string) (ProcessState, error)
Descendants(procID string) ([]string, error)
AttachProcess(requesterID, targetID, grantID string) (AttachResult, error)
DetachProcess(targetID string) (ProcessState, error)
GrantCrossChain(grantID, granteeID, targetID string) (Grant, error)
GrantStateOf(grantID string) (Grant, bool)
ProcessStateOf(procID string) (ProcessState, bool)
Explain(requesterID, targetID, grantID string) (Decision, error)
Stats() ScopeStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 进程标识与用户标识都不能为空，进程标识全局唯一；父进程为空表示根进程，非空时父进程必须已登记；子进程深度为父深度加一，超过 MaxDepth 返回 ErrDepthLimit；数量达到 MaxProcesses 返回 ErrProcessLimit；空标识返回 ErrInvalidProcess，重复标识返回 ErrProcessExists，未知父进程返回 ErrInvalidParent；ReparentProcess 只允许把进程挂到已登记、非自身且不会成环的进程下面，否则同样返回 ErrInvalidParent，改挂只影响之后的判定，已经成立的附加不受影响。
2. Descendants 返回全部直接与间接后代，不含自身，按深度升序、同深度按标识升序排列；未知进程返回 ErrProcessNotFound。
3. 附加要求请求者与目标都已登记且属于同一用户，用户不同返回 ErrUserMismatch；目标在请求者的后代链上时直接允许，路径记为 descendant，判定码为 descendant_chain，不消耗任何授权。
4. 目标不在后代链上时必须携带授权编号：没有编号返回 ErrScopeDenied 且判定码为 cross_chain；编号不存在返回 ErrGrantNotFound；授权绑定的请求者或目标与本次请求不一致返回 ErrGrantMismatch；授权已经核销返回 ErrGrantConsumed。
5. GrantCrossChain 签发授权时要求编号唯一、请求者与目标已登记、数量不超过 MaxGrants，签发后状态为 issued；核销与附加允许必须在同一个临界区完成，核销后状态为 consumed。
6. 同一请求者对同一目标的重复附加是幂等的：目标已经由该请求者附加时直接返回首次结果，不再次核销授权，也不增加允许计数；目标已经由其他请求者附加时返回 ErrAlreadyAttached。
7. DetachProcess 只允许解除已附加的目标，解除后目标回到未附加且 AttachedBy 清空，未附加返回 ErrNotAttached；解除不返还授权，用同一张已核销授权再次附加必须返回 ErrGrantConsumed。
8. Explain 是只读判定，返回与附加相同的允许标志、路径与判定码，但不得核销授权、不得改变附加状态；Stats 给出进程数、签发数、核销数、允许数与拒绝数。
9. 目标在检查之后被改挂父进程时，附加必须按检查开始时的层级结论落地，不得按新父链重新判定；授权签发者自身不需要位于任何后代链上，授权只按绑定的请求者与目标生效；两个请求者同时申请同一目标时只能有一个成功。
10. 所有入口在并发调用下串行推进，同一进程标识的并发登记只能有一个成功；快照覆盖进程、父子关系、授权状态与附加关系，恢复后已核销授权不得重新可用，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：改挂只改之后的判定，附加核销只认签发时的绑定；同一授权只能核销一次，解除附加不返还授权。交付时请给出跨链附加被拒、授权核销、改挂前后判定三组记录，每组的判定码与授权编号必须能互相对上；`go test ./...` 全绿即算完成，测试文件不可改动，也不能按固定标识返回结论。

## 运行方式

```bash
go test ./...
```
