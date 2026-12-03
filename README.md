# batch57-go-safety-auth-21 / jwks_cache_guard

模块路径：`gsb/batch57-go-safety-auth-21`
包名：`task`
实现文件：jwks_cache_guard.go
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-21` 导入实现）

## 题面

签名认证的验签侧最近连续出现三类互相牵连的现象：签名方刚公布新的密钥编号，某些边缘副本的每个请求都各自回源拉取密钥集，把签发方的密钥端点压到限流；同一时刻，另一批副本在密钥被移除后仍能验签通过；还有随机编号涌入后，缓存条目数持续增长，迟迟不回落。请在模块 gsb/batch57-go-safety-auth-21 的文件 jwks_cache_guard.go 中实现包名 task、核心类型 JwksCacheGuard 的验签密钥缓存守卫。

公开方法：
NewJwksCacheGuard(cfg JwksConfig, loader KeyLoader) *JwksCacheGuard
Config() JwksConfig
SetRound(round int64)
LoadKeySet(setID string) (KeySetSnapshot, error)
ForceRefresh(setID string) (RefreshResult, error)
VerifyKey(setID, kid, use, alg string) (KeyEntry, error)
IssuanceKey(setID, use, alg string) (KeyEntry, error)
MarkRotationGrace(setID, kid string, rounds int) (KeyEntry, error)
RetireKey(setID, kid string) (KeyEntry, error)
NegativeCacheSize(setID string) int
UnknownState(setID, kid string) (NegativeEntry, bool)
KeyState(setID, kid string) (KeyEntry, bool)
CurrentVersion(setID string) int
SweepExpired(setID string) int
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 缓存以密钥集为单位保存快照，每次成功加载版本号自增；每个密钥记录编号、用途、算法、所属密钥集、状态与宽限到期轮次，状态只有当前、宽限、已退役三种。
2. 按编号验签先查当前快照，未命中才触发刷新；同一密钥集的刷新必须单飞，刷新期间到达的同编号查询共享这一次结果，不得各自回源。
3. 未知编号触发的刷新不重置未知编号计数，只有显式加载成功才把该计数清零；每个刷新周期允许的未知编号次数有上限，超限直接拒绝。
4. 刷新成功仍没有该编号时写入负缓存并返回未知密钥；负缓存中的编号在到期前直接拒绝，不再回源。负缓存条目数有上限，满了以后新的未知编号直接拒绝，不挤占已有条目。
5. 刷新失败时保留旧快照与旧版本；此时未知编号按不可用处理，不能从旧快照任取一枚密钥顶替验签。
6. 当前密钥可被标记为宽限并给出生效轮次与到期轮次；宽限内该编号仍可验签，但不能作为签发密钥。签发查询在只有宽限密钥匹配时返回明确错误。
7. 宽限到期或显式退役后，该编号验签返回已退役；退役是终态，重复退役返回同一状态，已退役密钥不得复活。
8. 新快照里重新出现同一编号时，以新快照的用途与算法为准，旧状态不覆盖新记录。
9. 负缓存条目在到期轮次后失效，清扫只移除到期条目并返回数量，未到期条目保留；过期条目不得继续阻挡后续判断。
10. 快照包含每个密钥集的版本、密钥状态、宽限到期轮次与负缓存条目；恢复原子替换全部缓存，损坏载荷返回错误且现有缓存不变。
11. 所有查询与写入串行化；同一密钥集的加载在任一时刻只允许一个正在执行，等待方共享该次加载的结果，不得重复发起。

硬约束：同一密钥集的刷新单飞，等待者共享同一个结果，不得放大回源次数；负缓存条目数与单周期未知编号次数双上限，超限一律拒绝；宽限与退役状态必须随快照保存，恢复后保持原有判定。

验收：交回每个密钥集的版本推进记录、未知编号的负缓存与拒绝结果，以及宽限到期前后的验签与签发判定；交付前在本地执行 go test ./...，15 条用例须全部通过。

## 运行方式

```bash
go test ./...
```
