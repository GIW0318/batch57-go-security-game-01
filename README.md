# batch57-go-safety-other-05 / tenant_cache_partition

模块路径：`gsb/batch57-go-safety-other-05`
包名：`task`
实现文件：`tenant_cache_partition.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-other-05` 导入实现）

## 题面

共享缓存在租户策略换代后仍在返回旧内容：请求方不属于共享范围，却拿到了别的租户写入的载荷；换代只失效了直接归属的条目，挂着派生关系的下游条目照样命中；租户关闭后，它名下的条目还能被读出来。缓存必须按归属与共享范围逐条裁决，失效要沿着派生关系传播。请在模块 `gsb/batch57-go-safety-other-05` 的文件 `tenant_cache_partition.go` 中实现包名 `task`、核心类型 `TenantCachePartition` 的跨租户缓存归属与失效传播。

公开接口（签名需与下列接口逐字一致）：
NewTenantCachePartition(cfg PartitionConfig) *TenantCachePartition
Config() PartitionConfig
Put(key, owner, payload string, scope []string, derivedFrom string) (CacheEntry, error)
Get(key, requester string) (HitResult, error)
SetTenantGeneration(tenant string, generation int) (InvalidationResult, error)
Generation(tenant string) int
CloseTenant(tenant string) (InvalidationResult, error)
EntryOf(key string) (CacheEntry, bool)
Entries() []CacheEntry
Stats() PartitionStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为与边界：
1. 构造上限为正，否则写入、换代、关闭都返回 ErrInvalidConfig；键在分区内唯一，重复返回 ErrEntryExists，条目数达到上限返回 ErrEntryLimit。
2. 写入校验：键与归属租户去空白后非空，共享范围成员去空白后非空，去重并按字典序排列且必须包含归属租户；不合法分别返回 ErrInvalidEntry、ErrInvalidTenant、ErrInvalidScope、ErrScopeMissingOwner。
3. 归属租户已关闭时不再接受新条目，返回 ErrTenantClosed；派生条目必须指向已存在且仍有效的源条目，源不存在返回 ErrDerivedNotFound，源已失效或已墓碑返回 ErrDerivedInvalid。
4. 命中门槛：请求方等于归属租户直接命中；否则只有请求方在共享范围里才命中；范围之外未命中且不得返回载荷，原因记为 out_of_scope；键不存在记为 absent。
5. 条目状态只有有效、已失效、已墓碑三种；已失效与已墓碑对任何请求方都未命中，原因分别为 invalidated 与 tenant_closed；已关闭租户发起的请求一律 tenant_closed。
6. 策略换代：代际只能严格递增，否则 ErrGenerationOrder；换代把该租户归属的全部有效条目转为已失效，返回本次变更的键与新一代际。
7. 失效传播：任何条目只要其源条目已失效或已墓碑，自身立即失效；传播沿派生关系逐级进行，跨不同归属租户也要覆盖，不允许留下仍可命中的下游副本。
8. 租户关闭：把该租户归属的全部条目转墓碑，并沿派生关系把下游条目一并转墓碑；重复关闭幂等，返回空变更。
9. 关闭与换代只改状态、不删条目；已失效与已墓碑条目仍占上限，重新写入同一键返回 ErrEntryExists。
10. 共享范围按各条目自己登记的范围解释，派生条目不继承源条目的范围；跨租户命中只看被请求条目自身的范围。
11. 查询与统计：单条查询返回键、是否命中、归属、载荷与原因；条目列表按键稳定排序；统计给出条目总数、有效、已失效、已墓碑、上限与已关闭租户数，且与当前状态一致。
12. 快照保存配置、条目、各租户代际与已关闭租户集合；恢复后命中结论、状态与统计一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。写入、换代、关闭与命中判定必须串行，失效传播与命中判定不得交错。

硬约束：跨租户命中只能在共享范围内成立；失效沿派生关系传播且不可回退；关闭是终态；快照恢复后状态不回退。交付时请给出三组键的对照：同租户命中、范围外未命中、换代后整链失效，分别写清归属、范围、状态与命中原因，并说明为什么范围外不能拿到载荷。

## 运行方式

```bash
go test ./...
```
