# batch57-go-safety-vuln-14 / component_alias_chain

模块路径：`gsb/batch57-go-safety-vuln-14`
包名：`task`
实现文件：`component_alias_chain.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-vuln-14` 导入实现）

## 题面

一份漏洞公告引用的历史 SBOM 在组件改名后出现解析死循环：别名边首尾相接，查询一直走不出去；另一条链在中间断掉后，系统按名称相似度猜了一个当前身份，还把旧记录一起改写；这类链一旦被猜错，漏洞公告就会落到错误的组件上。请在模块 gsb/batch57-go-safety-vuln-14 的文件 component_alias_chain.go 中实现包名 task、核心类型 ComponentAliasChain 的组件别名链解析。

关键方法签名：
NewComponentAliasChain(cfg AliasConfig) *ComponentAliasChain
Config() AliasConfig
RegisterIdentity(tenant, name string) (Identity, error)
RegisterAlias(tenant, from, to string) (AliasEdge, error)
Resolve(tenant, name string) (ResolveResult, error)
ChainPath(tenant, name string) []string
ResolveMany(tenant string, names []string) []ResolveResult
PendingNames(tenant string) []PendingName
AssignPending(tenant, name, identity string) (AliasEdge, error)
AliasCount(tenant string) int
AuditTrail(tenant string) []AuditEntry
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 租户标识非空；首次登记身份或别名时创建租户，租户数到顶返回 ErrTenantLimit；不同租户的同名组件互不影响，解析、待归属与审计都按租户隔离。
2. RegisterIdentity 要求名称非空且同租户唯一，重复返回 ErrIdentityExists；名称作为别名目标后仍可登记为当前身份，已登记身份也可以成为之后改名的起点。
3. RegisterAlias 要求起点与终点非空且不同；起点在租户内只能有一条出边，重复登记返回 ErrAliasExists；每个租户的别名数到顶返回 ErrAliasLimit；登记失败不得改动已有边。
4. 登记前从终点沿已登记出边前进做环检测，若回到起点则拒绝登记并返回 ErrCycle；自环按环处理。已有边不得被覆盖或删除。
5. Resolve 从查询名沿出边前进并保留每一步；到达已登记当前身份且没有出边即成功，返回当前身份与完整路径；经过的边数超过链长上限返回 ErrChainTooLong。
6. 到达没有出边且未登记为当前身份的名称即断点，整条链失败返回 ErrBrokenChain，已走路径必须保留，不得按名称相似度猜测，也不得改写历史记录。
7. 从未在任何边中出现、也非当前身份的名称，解析返回 ErrUnknownName 并进入该租户的待归属缓冲，记录首次序号与尝试次数；重复查询只增加尝试次数，待归属按名称升序返回。
8. AssignPending 只处理待归属名称，目标必须是已登记当前身份；成功写入一条别名、移出待归属并留审计；非待归属返回 ErrUnknownPending，目标未登记返回 ErrUnknownIdentity。
9. ResolveMany 按输入顺序返回结果，单个名称失败不影响其他名称；未知名称照常进入待归属。
10. 同一别名图对同一查询的解析结果唯一且路径顺序固定；ChainPath 只读，不产生待归属；别名登记与解析必须串行，并发登记同一条边也只能成功一次，且不得产生环或同一名称的两条出边。
11. 快照覆盖租户、身份、别名与待归属；恢复时重建图并校验无环、出边唯一、数量在上限内，损坏或成环返回 ErrBadSnapshot 且现有内容不变。

硬约束：解析只沿已登记边推进，遇环或断点整链失败并保留已走路径；历史记录不改写；登记与解析在同一把锁内串行。交付时给出一次断点链的完整路径与待归属清单，标明每个节点是已登记身份还是断点。

## 运行方式

```bash
go test ./...
```
