# batch57-go-safety-vuln-03 / component_identity_normalizer

模块路径：`gsb/batch57-go-safety-vuln-03`
包名：`task`
实现文件：`component_identity_normalizer.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-vuln-03` 导入实现）

## 题面

同一条组件在两次汇总里变成了三个条目：限定符参与了身份键，架构不同就被当成不同组件；两个来源给出的摘要互相矛盾，却被合并成了一个值；撤回一个来源之后，簇里的限定符还留着它贡献的内容。请在模块 `gsb/batch57-go-safety-vuln-03` 的文件 `component_identity_normalizer.go` 内实现包名 `task`、核心类型 `ComponentIdentityNormalizer` 的多来源组件身份归一器，结果供漏洞匹配与审计留痕使用。

关键方法签名：
NewComponentIdentityNormalizer(policies []SourcePolicy) (*ComponentIdentityNormalizer, error)
Policies() []SourcePolicy
Submit(entry ComponentEntry) (string, error)
WithdrawSource(source string) (int, error)
WithdrawEntry(entryID string) error
Normalize() []ClusterState
Cluster(id ComponentID) (ClusterState, bool)
CandidatesFor(id ComponentID) []Candidate
Conflicts() []ClusterState
Stats() NormalizerStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 组件身份只由生态、命名空间、名称、版本四段组成；生态与命名空间按小写归一，名称与版本保持原样区分大小写，限定符不进入身份键。
2. 来源策略在构造时登记，来源名唯一且非空、可信度为非负整数；空白、重复或负可信度返回 ErrInvalidSource，来源数超过 MaxSources 返回 ErrSourceLimit。
3. 提交入口校验条目标识与来源非空、生态与名称与版本非空、来源已登记；摘要去空白并转小写后必须是 8 到 128 位十六进制，否则返回 ErrInvalidEntry；限定符个数超过 MaxQualifiers 返回 ErrQualifierLimit，条目总数超过 MaxEntries 返回 ErrEntryLimit。
4. 条目按条目标识幂等：同标识同内容重复提交返回同一标识且不新增条目，同标识不同内容返回 ErrEntryConflict。
5. 同一身份键下的条目按摘要聚簇；只有一个摘要时合成一个簇，来源列表按名称升序去重，限定符按键合并，每个键取可信度最高来源的值，可信度相同取来源名升序靠前者，同来源内多条按条目标识升序取先者。
6. 出现两个及以上不同摘要时该身份标记为冲突：不给出合成摘要与合成限定符，按摘要各生成一个隔离候选，候选只包含持有该摘要的来源，候选按摘要升序排列。
7. 归一结果按身份键升序返回全部簇；冲突查询只返回冲突簇；候选查询按摘要升序返回该身份的候选，非冲突身份返回空。
8. 撤回来源移除该来源的全部条目并重算簇：原本冲突的身份在只剩一个摘要时回到合成状态，限定符回落到剩余来源，返回被移除的条目数。
9. 撤回条目只移除该条目本身，其余来源与条目的贡献保持不变；撤回未登记来源返回 ErrUnknownSource，撤回不存在条目返回 ErrEntryNotFound。
10. 同一来源在同一身份键下提交互相矛盾的摘要时，该来源整体退出该簇且不产生候选，若簇因此不再有任何来源，该身份从归一结果中消失；同一来源同摘要的多条条目按条目标识升序取先出现的限定符值。
11. 只在部分来源出现的限定符按可用来源合并，缺失不视为拒绝；身份键、来源集合与摘要集合相同的情况下，归一结果与提交顺序无关。
12. 并发提交、撤回与归一必须串行；统计汇总条目数、已合成簇数、冲突身份数、候选数与撤回条目数；快照保留来源、条目、簇与冲突候选，恢复原子，损坏载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：身份键只含四段，限定符只作属性合并；摘要冲突必须隔离为多个候选，不得用任一方覆盖另一方；来源撤回后簇必须重算且只摘除该来源的贡献；同一来源集合的合成结果唯一。冲突候选在来源撤回后随摘要集合收缩，不再有来源支持的候选一并消失。

## 运行方式

```bash
go test ./...
```
