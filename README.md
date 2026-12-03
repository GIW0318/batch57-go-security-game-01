# batch57-go-safety-vuln-10 / callgraph_reach_verdict

模块路径：`gsb/batch57-go-safety-vuln-10`
包名：`task`
实现文件：`callgraph_reach_verdict.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-vuln-10` 导入实现）

## 题面

一份组件漏洞清单里，两个函数被标成可利用，但其中一个其实无法从任何入口点到达；另一个函数有一条调用边尚未解析，判定却把它当成不可达；入口点新增之后，旧结论仍被继续引用，追溯时只能看到最新一代，之前的路径已经找不回来。请在模块 gsb/batch57-go-safety-vuln-10 的文件 callgraph_reach_verdict.go 里实现包名 task、核心类型 CallgraphReachVerdict 的可达性判定器，所有函数、边与入口点都在内存中维护。

公开接口：
NewCallgraphReachVerdict(cfg VerdictConfig) *CallgraphReachVerdict
Config() VerdictConfig
AddFunction(id string, vulnerable bool) (Function, error)
MarkVulnerable(id string, vulnerable bool) (Function, error)
AddCallEdge(from, to string, resolved bool) (CallEdge, error)
SetEntryPoints(ids []string) error
Evaluate() (Verdict, error)
VerdictOf(generation int) (Verdict, bool)
Generations() []int
Explain(functionID string) (ReachExplanation, bool)
Stats() VerdictStats
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 函数标识非空白且唯一，重复返回 ErrFunctionExists，数量超过 MaxFunctions 返回 ErrFunctionLimit，非法标识返回 ErrInvalidFunction。
2. 调用边两端都必须已登记，空白端点或自环返回 ErrInvalidEdge，未知端点返回 ErrFunctionNotFound，同向重复边返回 ErrEdgeExists，边数超过 MaxEdges 返回 ErrEdgeLimit。
3. 入口点集合必须非空且全部已登记，空集合返回 ErrInvalidEntries，未知标识返回 ErrFunctionNotFound；集合按标识升序保存，重复标识只保留一个。
4. Evaluate 从入口点沿调用边正向遍历；遍历顺序按目标标识升序确定，保证同一图与同一入口集得到唯一结论。
5. 结论绑定入口点集合与调用图摘要：摘要按函数与边的稳定排序计算，只看内容和解析状态，不依赖登记次序；入口集或摘要任一变化都使当前结论失效。
6. 未解析的调用边按保守可达处理：该边的目标函数进入可达集合，同时进入保守清单；保守清单只列因为未解析边而被纳入的函数，按标识升序。
7. 同一函数若存在多条到达路径，只要其中任意一条经过未解析边，该函数就必须留在保守清单里，不能因为另一条路径完全解析就把它移出。
8. 脆弱可达清单是可达集合与脆弱标记的交集，按标识升序；没有脆弱函数可达时返回空清单而不是其它形式。
9. 每次失效后的下一次 Evaluate 生成新一代结论，代号从 1 开始单调递增；旧代结论保留为只读，标记 stale 并记录失效原因，不得被新结论覆盖。
10. 入口点缩减同样使当前结论失效，下一次 Evaluate 按缩减后的集合重算；已经产生的历史代号不删除，仍可按代号查询。
11. VerdictOf 按代号返回历史结论，未知代号返回 false；返回的切片是副本，调用方修改不影响已存结论；Generations 按升序返回全部保留代号；Stats 返回函数数、边数、保留代号数与当前代号。
12. Explain 只在当前结论上工作，返回目标是否可达、从入口点到目标的确定性路径、是否属于保守项以及所属代号；目标不可达或不存在时返回 false，快照恢复后路径与代号保持一致。

硬约束：同一调用图摘要与同一入口集只能得到唯一结论；未解析边一律按保守可达处理；结论按代号只读保留，新代只新增不覆盖；入口集与摘要双绑定，任一变化立即失效。交付时给出两代结论的入口集、摘要、脆弱可达清单与保守清单，并标出第二代相对第一代新增或失效的函数。

## 运行方式

```bash
go test ./...
```
