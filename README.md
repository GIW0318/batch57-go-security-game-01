# batch57-go-safety-net-12 / sni_cert_catalog

模块路径：`gsb/batch57-go-safety-net-12`
包名：`task`
实现文件：`sni_cert_catalog.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-net-12` 导入实现）

## 题面

同一台边缘节点上，两个租户各自登记了同名服务器名；精确条目还在暂存、通配条目已经启用的窗口里，连接却选中了通配证书；两条通配条目的优先顺序在不同连接上给出了不同结果；已经取代的条目仍在参与匹配。同一租户内两个通配条目的登记顺序一换，连接拿到的证书也跟着换。请在模块 `gsb/batch57-go-safety-net-12` 的文件 `sni_cert_catalog.go` 中实现包名 `task`、核心类型 `SniCertCatalog` 的证书目录，只使用标准库。

公开接口：
NewSniCertCatalog(cfg CatalogConfig) *SniCertCatalog
Config() CatalogConfig
Register(entryID, tenant, serverName string) (CertEntry, error)
MarkReady(entryID string) (CertEntry, error)
Enable(entryID string) (CertEntry, error)
Supersede(entryID string, retainUntil int64) (CertEntry, error)
Remove(entryID string) (CertEntry, error)
SetDefault(tenant, entryID string) error
Match(tenant, serverName string) (MatchResult, error)
Acquire(tenant, serverName string) (PinnedMatch, error)
Entries(tenant string) []CertEntry
SweepRetained(tick int64) []CertEntry
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 登记时条目标识全局唯一，重复返回 ErrEntryExists；租户与服务器名去掉首尾空白后不能为空；同一租户内归一化后的服务器名不能重复，否则返回 ErrDuplicatePattern；条目总数达到 MaxEntries 返回 ErrEntryLimit；新条目为 staged。
2. 服务器名归一去首尾空白、转小写、去掉末尾的点；通配只接受单个前导星号加点的形式，其余含星号的形式返回 ErrInvalidServerName。
3. MarkReady 只接受 staged，ready 上重复调用幂等，其余状态返回 ErrEntryState；Enable 只接受 ready，未就绪返回 ErrNotReady，已启用重复调用幂等；状态只能向前迁移，已启用条目不能退回 ready。
4. 匹配只在同一租户内进行，候选只包含 enabled 条目；staged、ready、superseded、removed 一律不参与匹配。
5. 优先序固定三级：精确命中高于通配命中，通配命中高于默认证书；通配之间取后缀最长的条目，同长按条目标识字典序。通配只覆盖比后缀多一级的服务器名，多级后缀不命中。
6. 未携带服务器名时使用该租户的默认条目；没有默认条目或默认条目未启用时返回 ErrNoCertificate。
7. SetDefault 只接受本租户已启用的条目，否则返回 ErrEntryState 或 ErrEntryNotFound；每个租户至多一个默认条目。
8. Supersede 只接受 enabled，保留到期刻度按参数记录；已取代条目重复调用幂等；同时保留的已取代条目数达到 MaxRetained 返回 ErrRetainedLimit。
9. SweepRetained 把到期刻度不晚于参数的已取代条目移出目录，返回按条目标识排序的移除记录，重复调用返回空；保留刻度先到的条目先移除，不按登记顺序；Entries 按服务器名与条目标识稳定排序，包含保留期内的已取代条目。
10. Acquire 按当前目录给出钉扎结果并记录目录代次，之后目录变化不影响已返回的结果；快照覆盖条目状态、默认关系与代次，恢复后 Match 一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：同一服务器名的命中结果只由固定优先序与条目标识的字典序决定，不随登记顺序变化；未就绪与已取代条目永久不参与匹配；每个租户的目录互相隔离，默认证书也只能在本租户内生效；条目数与保留条目数都有上限。

交付时给出一个服务器名同时命中精确与通配两张条目时的选择结果，并注明落选条目是被优先序淘汰，还是因为状态未就绪或已取代。

## 运行方式

```bash
go test ./...
```
