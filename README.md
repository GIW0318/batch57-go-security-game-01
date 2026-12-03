# batch57-go-safety-vuln-15 / sbom_coverage_gate

模块路径：`gsb/batch57-go-safety-vuln-15`
包名：`task`
实现文件：`sbom_coverage_gate.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-vuln-15` 导入实现）

## 题面

覆盖率报告显示全部干净，门禁放行后仍出现了名册里没有的组件：软件清单声明了两个锁定名册之外的包，报告只按名册求差，把多出来的项直接忽略；名册随后扩容，旧结论继续被门禁引用；未知组件多到超过展示上限时，列表被静默截断。请在模块 gsb/batch57-go-safety-vuln-15 的文件 sbom_coverage_gate.go 里实现包名 task、核心类型 SbomCoverageGate 的覆盖率判定与未知组件拦截；不访问网络，也不解析真实清单文件。

关键方法签名：
NewSbomCoverageGate(cfg GateConfig) *SbomCoverageGate
Config() GateConfig
AddRosterComponent(id ComponentID) (int, error)
RosterSize() int
SubmitSBOM(ids []ComponentID) (int, error)
SbomSize() int
SetPolicy(minCoverageBps int) (Policy, error)
Policy() Policy
Evaluate() (CoverageReport, error)
Verdict() (CoverageReport, bool)
Gate() (bool, string)
UnknownComponents() []ComponentID
AuditEvents() []AuditEvent
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 组件身份由生态、名称、版本三个字段组成，逐字比较；任一项去空白后为空返回 ErrInvalidComponent。版本区分大小写，生态与名称按去空白后的原样比较。
2. 名册登记：新身份追加并让名册版本加一；重复身份幂等，不重复计数也不加版本；名册条数到上限返回 ErrRosterLimit。AddRosterComponent 返回当前名册版本。
3. SBOM 提交：一次提交去重后保存为最新声明集合，提交版本加一；条数到上限返回 ErrComponentLimit；SubmitSBOM 返回提交版本。模块只保留最近一次提交，旧提交不参与计算。
4. 策略：构造时策略版本为 1、覆盖率门槛为 10000 个基点；SetPolicy 取值 0 到 10000，越界返回 ErrCoverageRange，每次调用都产生新策略版本，即使门槛相同。
5. 覆盖率按名册求：遍历名册，声明集合中存在的计为已覆盖；已覆盖数乘 10000 再整除名册条数得到基点，结果向下取整。
6. 未知组件有两个来源：名册中未被声明覆盖的，以及 SBOM 声明但不在名册中的；两者都进入未知列表，名册差集按名册登记顺序在前，声明差集按提交顺序在后，列表内不重复。
7. 未知列表最多保留配置上限条，超出部分只计数并在报告中标记截断；未知总数始终是完整数量，不受截断影响。
8. Evaluate 要求名册非空且至少提交过一次 SBOM，否则返回 ErrEmptyRoster 或 ErrNoSBOM；计算并保存报告，报告带名册版本、提交版本与策略版本。
9. 门禁判定：未知总数为零且覆盖率不低于门槛才通过；未知非空时原因码为 unknown_components，否则覆盖率不足时原因码为 coverage_below_threshold，通过时原因码为空。
10. 报告保存后，名册、提交或策略任一版本变化都让旧报告过期；Verdict 返回最近报告并标注 Stale；Gate 在没有报告时返回 no_verdict，在报告过期时返回 stale_verdict 且不放行，未过期且通过才返回 true。
11. UnknownComponents 返回最近报告未知列表中的身份副本，保持报告内顺序；外部修改不影响内部记录。
12. 并发登记不同身份必须全部计入，名册版本按实际追加次数递增；快照覆盖名册、声明集合、策略、版本与最近报告，恢复整体生效，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：未覆盖组件与名册外声明都记为未知，任何未知非空都不得放行；门槛与判定绑定策略版本，名册、提交或策略变化后必须重算；未知清单展示受上限约束但总数完整；并发登记必须原子。交回时给出名册扩容前后的覆盖率与未知清单、策略版本变化后的门禁结论，以及未知列表截断前后的总数。

## 运行方式

```bash
go test ./...
```
