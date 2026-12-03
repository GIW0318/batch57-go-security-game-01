# batch57-go-safety-auth-03 / refresh_family_guard

模块路径：`gsb/batch57-go-safety-auth-03`
包名：`task`
实现文件：`refresh_family_guard.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-03` 导入实现）

## 题面

刷新凭据在认证会话续期时重复使用后仍能换到新的访问凭据：一次已经消费掉的旧代凭据被再次提交，服务只回了凭据无效，家族里其他分支照样能继续刷新；两个并发刷新各自派生出下一代，家族链出现分叉；家族被撤销后，先前派生的后代仍被当作可用。另一个主体在短时间内建立了过多家族，把活跃家族的额度耗尽。

请在模块 `gsb/batch57-go-safety-auth-03` 的文件 `refresh_family_guard.go` 中实现包名 `task`、核心类型 `RefreshFamilyGuard` 的刷新凭据家族代际轮换。对外接口如下：

NewRefreshFamilyGuard(cfg GuardConfig) *RefreshFamilyGuard
Config() GuardConfig
StartFamily(subjectID, token string) (Family, error)
Refresh(token string) (RefreshResult, error)
RevokeFamily(familyID, reason string) (Family, error)
FamilyStatus(familyID string) (Family, bool)
Chain(familyID string) ([]Generation, error)
ActiveFamilies(subjectID string) int
MarkUsed(token string) (Generation, error)
TokenStatus(token string) (Generation, bool)
SweepExpired(idleSeqs int) int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 建立家族要求主体与初始凭据非空白，主体空白返回 ErrInvalidSubject，凭据空白返回 ErrInvalidToken；凭据全局唯一，重复返回 ErrTokenExists；同一主体活跃家族数达到 MaxActiveFamiliesPerSubject 返回 ErrFamilyLimit。
2. 新家族为活跃状态，当前代为第 1 代，首代凭据为当前代；家族标识按建立顺序生成，撤销不回收标识。
3. Refresh 只接受当前代且未消费的凭据，成功时把该代标为已消费并派生下一代，返回新凭据、代数与前一代凭据。
4. 已消费的凭据再次提交视为泄露：整个家族立即撤销，返回 ErrTokenConsumed；此后家族内任何凭据刷新都返回 ErrFamilyRevoked。
5. 同一家族的刷新在同一把锁内完成，两个并发刷新只有一个能拿到下一代，另一个按已消费处理，代际链条只允许一个后继。
6. 代际达到 MaxGenerationsPerFamily 后拒绝继续派生并返回 ErrGenerationLimit，不把当前代标记已消费，也不撤销家族。
7. RevokeFamily 撤销整个家族并记录原因与撤销序号，重复撤销返回首次记录；原因空白返回 ErrInvalidReason，家族不存在返回 ErrFamilyNotFound。
8. Chain 按代数升序返回全部代际，只有活跃家族的当前代标记可用；家族撤销后所有代际都不可用，链记录本身保留。
9. MarkUsed 把当前代标记为已消费但不派生下一代；对已消费代再次标记按泄露处理并撤销家族。
10. TokenStatus 按凭据返回代数、状态与可用标记；未知凭据返回不存在标记，已撤销家族的凭据仍可查询但不可用。
11. ActiveFamilies 统计同一主体的活跃家族；SweepExpired 按逻辑序号清理空闲达到阈值的家族并返回清理数量，被清理家族的凭据此后视为未知，清扫过程不读外部时钟。
12. 快照与审计记录包含家族、代际链、凭据、撤销原因与逻辑序号；恢复后刷新、查询与计数一致，损坏载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：已消费代不得再派生后继，旧代重用要让整族失效而不是只拒绝这一次（并发/原子、幂等/顺序）；并发刷新只能有一个胜者；家族与主体的额度只拒绝新建，不回收活跃家族（上限/预算）。交付时给出同一家族在重用前后的代际链与撤销原因，以及并发刷新后链条的后继数量。

## 运行方式

```bash
go test ./...
```
