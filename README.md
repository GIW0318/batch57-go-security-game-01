# batch57-go-safety-vuln-11 / runtime_reach_merger

模块路径：`gsb/batch57-go-safety-vuln-11`
包名：`task`
实现文件：`runtime_reach_merger.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-vuln-11` 导入实现）

## 题面

运行时探针把命中写进漏洞图谱之后，同一批函数的可达结论开始互相矛盾：一个静态判定不可达的函数只被探针命中一次，导出结果就变成了可疑可达；另一条记录在证据早已过期后仍保持提升；还有函数本来静态可达，只因为最近一段时间没有命中就被降成不可达。下游据此排出的修补顺序在几天里改了三次。请在模块 `gsb/batch57-go-safety-vuln-11` 的文件 `runtime_reach_merger.go` 中实现包名 `task`、核心类型 `RuntimeReachMerger` 的合并器，只使用标准库。

公开接口：
NewRuntimeReachMerger(cfg ReachConfig) *RuntimeReachMerger
Config() ReachConfig
RegisterStatic(symbol string, reachable bool) (StaticConclusion, error)
SubmitHit(symbol string, tick int64) (Observation, error)
Advance(tick int64) ([]EvidenceExpiry, error)
Merge(symbol string) (MergedConclusion, bool)
Sources(symbol string) []SourceRef
Pending() []Observation
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 静态基线按函数标识登记；标识去掉首尾空白后不能为空且全局唯一，重复登记返回 ErrSymbolExists，空白返回 ErrInvalidSymbol，条数达到 MaxSymbols 返回 ErrSymbolLimit。静态可达记 reachable，静态不可达记 unreachable。
2. 运行时命中只接受已登记的函数，未知标识返回 ErrSymbolNotFound；tick 只增不减，回退返回 ErrTickRegression；同一函数在同一 tick 的重复提交只累计一次，并返回 Counted 为假。
3. 静态不可达的函数首次命中开启观察窗口，窗口从该次命中的 tick 起算，长度固定为 WindowTicks；后续命中既不延长窗口，也不重置窗口起点。
4. 窗口内累计命中次数达到 PromoteThreshold 才把结论提升为 suspected；未达门槛的命中只记录次数，结论仍是 unreachable。
5. 提升后的证据在窗口结束之后继续有效 EvidenceTicks，绝对到期时刻等于窗口结束时刻加上 EvidenceTicks；窗口之外的命中不计次数，也不改变到期时刻。
6. 证据到达绝对到期时刻即失效，结论回落到静态基线；窗口结束仍未达门槛时只关闭窗口并留下一条 window_closed 结算记录，结论同样停在 unreachable。
7. 静态可达的函数不因运行时未命中而降级；它上面的运行时命中只追加来源说明，不产生 suspected。
8. Advance 推进逻辑时钟并结算所有窗口与到期，返回按函数标识排序的结算记录；同一 tick 重复调用返回空。时间只由参数给出，不读系统时钟。
9. Merge 同时给出静态结论、运行时结论与合并结论；两者不一致时并列保留。Sources 按静态在前、运行时在后的顺序列出命中次数、首次与末次 tick、到期时刻。
10. 观察中的函数数受 MaxPending 约束，超出的新窗口返回 ErrPendingLimit，已在窗口内的函数继续累计；该上限只约束同时观察的函数，不约束历史命中。
11. 同一函数的并发提交只产生一个窗口和一条命中次数序列，所有调用看到同一个窗口起点。
12. 快照覆盖静态基线、窗口、命中次数、证据到期与逻辑时钟；恢复后 Merge 与 Pending 一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：运行时证据只能提升静态不可达的结论，不能反过来降低静态可达的结论；窗口与证据各有固定的时钟上限；命中累计按窗口幂等，同一 tick 不重复计数。

交付时把同一个函数在提升前、提升后、证据到期后三张结论并排给出，注明每一档的静态结论、命中次数与到期时刻，三张表必须与 Merge 的输出逐字段一致。

## 运行方式

```bash
go test ./...
```
