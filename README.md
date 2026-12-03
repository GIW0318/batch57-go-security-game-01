# batch57-go-safety-sys-10 / coredump_policy_guard

模块路径：`gsb/batch57-go-safety-sys-10`
包名：`task`
实现文件：`coredump_policy_guard.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-sys-10` 导入实现）

## 题面

一个服务进程在崩溃后生成了转储，但转储里出现了本不该落盘的凭据区域；同一主机上另一个特权进程崩溃时也照常写了文件；有人把转储目标路径换成了另一个目录，写入仍然成功；转储超过上限后，文件被从中间截断，裁剪清单和实际内容对不上。请在模块 gsb/batch57-go-safety-sys-10 的文件 coredump_policy_guard.go 里实现包名 task、核心类型 CoredumpPolicyGuard 的转储策略守卫，所有区域与目标都在内存中登记和校验。

公开接口：
NewCoredumpPolicyGuard(cfg DumpConfig) *CoredumpPolicyGuard
Config() DumpConfig
RegisterProcess(processID string, privileged, allowDump bool) (ProcessPolicy, error)
RegisterRegion(processID, regionID string, sizeBytes int64, class string, priority int) (Region, error)
RegisterTarget(targetID, path string) (DumpTarget, error)
ValidateTarget(targetID, path string) (DumpTarget, error)
EvaluateDump(processID, targetID string) (DumpDecision, error)
CommitDump(decisionID string) (DumpResult, error)
DecisionOf(decisionID string) (DumpDecision, bool)
TargetOf(targetID string) (DumpTarget, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 进程标识非空白且唯一，同一标识重复登记时只有特权位与放行位一致才按幂等返回，否则返回 ErrProcessExists；进程数超过 MaxProcesses 返回 ErrProcessLimit。
2. 区域必须挂在已登记进程下，区域标识非空白，大小为正，类别只允许 public、private、credential、shared，优先级取 1 到 10；任一项不合法返回 ErrInvalidRegion，同进程内重名返回 ErrRegionExists，总数超过 MaxRegions 返回 ErrRegionLimit。
3. 目标标识与路径都必须非空白，同一目标以相同路径重复登记时版本不变，目标版本从 1 开始，数量超过 MaxTargets 返回 ErrTargetLimit；登记只记录路径与版本，不做任何文件写入。
4. ValidateTarget 要求目标存在且传入路径与登记路径逐字相同，未知目标返回 ErrTargetNotFound，路径不同返回 ErrTargetPath；校验成功后返回带版本的记录，重复校验幂等。
5. EvaluateDump 要求目标已经校验且版本一致，未校验返回 ErrTargetUnverified，进程或目标未知分别返回 ErrProcessNotFound 与 ErrTargetNotFound；每次评估生成新的决定标识。
6. 特权进程未显式放行时整份转储丢弃：决定标记 discarded、原因码为 privileged、保留区域为空、总字节为零，CommitDump 返回 ErrDecisionDiscarded 且不写任何内容。
7. 特权进程显式放行时只保留 public 区域，private 与 credential 全部裁剪；非特权进程保留 public 与 private，credential 一律裁剪，凭据区域在任何进程下都不得进入转储。
8. 决定里的保留区域与裁剪区域清单都按区域标识升序排列，总字节只统计保留区域；决定生成后即封存，清单不再变化，重复查询返回同一内容。
9. 转储总字节超过 MaxDumpBytes 时按区域优先级从低到高整块裁剪，直到不超上限；裁剪以区域为单位，不得按固定长度切分，也不得改写保留区域的内容。
10. 共享区域按所有登记进程中最严格的裁剪口径处理：只要有一个相关进程不允许落盘，该区域就进入裁剪清单；共享区域的字节只计一次。
11. CommitDump 只对已封存且未丢弃的决定生效；写入前重新核对目标版本，版本在评估之后发生变化返回 ErrTargetReplaced 且不写入；同一决定重复提交返回同一结果，不重复写入。
12. 快照覆盖进程、区域、目标版本与全部决定，恢复后决定仍可按标识查询且提交结果一致；损坏载荷返回 ErrBadSnapshot 且不改动现有状态。

硬约束：特权进程默认不落盘，落盘必须显式登记；目标校验与写入之间不得重新解析路径；裁剪清单与转储一起封存，封存后不可改写；转储大小受上限约束，超出部分按区域优先级整块裁剪。交付时给出同一进程在特权与非特权两种口径下的保留区域、裁剪区域与总字节，三列必须一一对应。

## 运行方式

```bash
go test ./...
```
