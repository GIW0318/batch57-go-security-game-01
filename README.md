# batch57-go-safety-sys-16 / rlimit_convergence_guard

模块路径：`gsb/batch57-go-safety-sys-16`
包名：`task`
实现文件：`rlimit_convergence_guard.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-sys-16` 导入实现）

## 题面

进程在切换可执行映像后发现资源上限被抬了回去：父进程此前把硬上限从三百下调到一百五，新映像却重新拿到了三百；同一批变更里还有一处软上限停在两百，高于已经下调的硬上限；另一个带临时增幅的进程在 exec 之后把增幅一起带进了新映像。

请在模块 gsb/batch57-go-safety-sys-16 的文件 rlimit_convergence_guard.go 中实现包名 task、核心类型 RlimitConvergenceGuard 的资源上限收敛。每次变更把基线软上限、硬上限与继承值收敛成一个三元组：硬上限在代际内只降不升，软上限不得越过硬上限，exec 只复制已经收敛的结果。

关键方法签名：
NewRlimitConvergenceGuard(cfg RlimitConfig) *RlimitConvergenceGuard
Config() RlimitConfig
RegisterResource(name string, soft, hard, inherited uint64) (RlimitTriple, error)
Limits(name string) (RlimitTriple, bool)
SetSoftLimit(name string, value uint64) (RlimitTriple, error)
LowerHardLimit(name string, value uint64) (RlimitTriple, error)
RaiseHardLimit(name string, value uint64, privileged bool) (RlimitTriple, error)
GrantTemporaryBoost(name string, value uint64, ticks int) (RlimitTriple, error)
AdvanceTicks(n int) int
ExecSettlement() (ExecResult, error)
Generation() int
AuditEvents() []AuditEvent
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 资源名去空白后不得为空，重复登记返回 ErrResourceExists；硬上限必须大于零，继承值不得高于登记时的硬上限，软上限不得高于硬上限，分别返回 ErrInvalidLimit 与 ErrSoftExceedsHard。
2. 软上限只能设为不高于当前硬上限的值，越界返回 ErrSoftExceedsHard；软上限等于硬上限是允许的边界，不得按越界拒绝；改写软上限不推进代际。
3. 硬上限只允许下调：高于当前硬上限返回 ErrHardNotDecreasing，相同值按幂等成功处理且不追加审计、不推进代际。
4. 硬上限有效下调时推进代际并先记一条 hard_lowered 审计；若原软上限高于新硬上限，软上限收敛到新硬上限并追加一条 soft_clamped 审计，from 与 to 分别是收敛前后的值。
5. 提高硬上限的请求一律拒绝并返回 ErrHardRaiseDenied，即使 privileged 为真也不放行；审计记录 hard_raise_denied，包含请求前后的值与特权标记，硬上限与代际都不变。
6. 临时增幅把有效软上限抬到指定值但不改基线、不推进代际：增幅值必须高于基线软上限且不高于硬上限，ticks 必须在 1 到 MaxBoostTicks 之间，分别返回 ErrInvalidBoost 与 ErrSoftExceedsHard。
7. AdvanceTicks 按逻辑 tick 递减增幅的剩余量，到期时清除增幅、恢复基线软上限并追加 boost_expired 审计，返回本次到期的增幅个数；未到期的增幅保留剩余量。
8. 增幅与硬上限下调同时发生时，有效软上限必须收敛到新硬上限之内，增幅值高于新硬上限时同步收敛，剩余 tick 保留，审计记下收敛前后。
9. exec 结算清除全部临时增幅，新映像拿到基线软上限、当前硬上限，继承值等于当前硬上限，代际加一；返回清除的增幅个数与新映像的三元组，审计追加一条 exec_settled。
10. 审计事件按追加次序带连续序号；同一资源的并发变更必须串行，同一目标值并发下调只产生一次有效代际推进，其余按幂等成功返回。
11. 快照覆盖配置、代际、每个资源的基线软上限、硬上限、继承值、增幅值与剩余 tick 以及审计事件；恢复后逻辑 tick 仍可继续推进；载荷不合法返回 ErrBadSnapshot 且现有内容不变。

硬约束：硬上限单调不增、软上限不得越过硬上限（上限/预算）；同代际变更串行且结果可重放（并发/原子）；审计只追加（顺序）。交付时给出下调前后与 exec 前后的三元组对照：软上限、硬上限、继承值、代际四列逐行对齐，并点明每一次收敛的审计序号。

## 运行方式

```bash
go test ./...
```
