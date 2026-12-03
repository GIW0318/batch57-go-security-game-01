# batch57-go-safety-auth-20 / auth_method_retirement

模块路径：`gsb/batch57-go-safety-auth-20`
包名：`task`
实现文件：`auth_method_retirement.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-20` 导入实现）

## 题面

账号只剩一种认证方式时退役请求被放行，排期落地后账号没有任何可用方式，登录被彻底锁死；另一类排期发起时看着另一种方式仍活跃，生效时那种方式已经先一步退役，退役照样落地；替换方式登记晚了，排期却保留下来，生效时无人可用；同一方式重复退役还生成了两条排期，生效校验被执行两次。请在模块 gsb/batch57-go-safety-auth-20 的文件 auth_method_retirement.go 里实现包名 task、核心类型 AuthMethodRetirementGuard 的退役守卫。

关键方法签名：
NewAuthMethodRetirementGuard(cfg RetirementConfig) *AuthMethodRetirementGuard
Config() RetirementConfig
SetNow(now time.Time)
EnrollMethod(accountID, methodID, kind string) (AuthMethod, error)
BeginRetirement(accountID, methodID string, lead time.Duration) (Retirement, error)
RegisterReplacement(accountID, methodID, replacementID, kind string, effectiveAt time.Time) (Replacement, error)
ActivateReplacement(accountID, replacementID string) (Replacement, error)
CancelRetirement(accountID, methodID string) (Retirement, error)
VerifyRetirement(accountID, methodID string) (Retirement, error)
ActiveMethods(accountID string) []AuthMethod
MethodsAt(accountID string, at time.Time) []AuthMethod
RetirementOf(accountID, methodID string) (Retirement, bool)
Retirements(accountID string) []Retirement
MethodOf(accountID, methodID string) (AuthMethod, bool)
Replacements(accountID string) []Replacement
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. EnrollMethod 三个参数任一空白返回 ErrInvalidMethod，账号随首次登记建立；未退役方式数达到 MaxMethodsPerAccount 返回 ErrMethodLimit；同一账号同一编号在未退役时重复登记返回 ErrMethodExists；已退役编号可以重新登记，新记录是新一代方式身份，旧退役记录只读保留并仍可按旧代号查到，便于审计。
2. 方式状态只有 active、pending_retirement、retired 三种，新登记为 active；已退役方式不可复活。
3. BeginRetirement 的生效时刻等于当前时刻加 lead：lead 不大于 0 或超过 MaxRetirementLead 返回 ErrInvalidLead；方式未知返回 ErrMethodNotFound；已退役返回 ErrMethodRetired；已有待生效排期则原样返回首次排期，不新建也不改生效时刻；账号排期条数达到 MaxRetirementsPerAccount 返回 ErrRetirementLimit。
4. 发起退役必须按生效时刻清点剩余可用方式：排除本方式后若为 0，返回 ErrLastMethod，不建立排期，方式保持 active。
5. MethodsAt 的口径：active 方式计入；pending_retirement 方式在 at 严格早于其生效时刻时计入，到达生效时刻后不再计入；替换方式在 at 不早于其生效时刻时计入；结果按方式标识升序，保证同一状态多次查询一致。
6. RegisterReplacement 只对已有待生效排期的方式成立：没有排期返回 ErrRetirementNotFound，替换编号或类型空白返回 ErrInvalidReplacement，生效时刻晚于退役生效时刻返回 ErrReplacementLate，与已有方式或替换编号重复返回 ErrReplacementExists，同一排期的替换数达到 MaxReplacementsPerRetirement 返回 ErrReplacementLimit。替换生效时刻恰好等于退役生效时刻时视为覆盖，计入且不重复计入退役方式。
7. ActivateReplacement 在当前时刻早于替换生效时刻时返回 ErrReplacementNotDue；到达后置为 active 并记录激活时刻；重复激活返回同一记录。
8. VerifyRetirement 在当前时刻早于生效时刻返回 ErrRetirementNotDue 且不改状态；到达后按生效时刻再清点一次（排除本方式）：仍有一种可用则方式转 retired、排期转 committed 并记录落地时刻；清点为 0 则方式回到 active、排期转 rolled_back 并返回 ErrRetirementRolledBack，不留下半退役。已退役方式重复校验返回既有 committed 记录。
9. CancelRetirement 只对待生效排期成立：排期转 cancelled、方式回到 active；没有待生效排期返回 ErrRetirementNotFound，已退役返回 ErrMethodRetired；回滚后再次发起要得到新的排期标识，旧排期只读保留。
10. 并发与原子：再清点与状态推进在同一临界区完成；同一方式并发校验只落地一次，所有调用看到同一落地时刻；校验失败必须整条排期一起回滚。
11. 幂等与顺序：同一方式重复发起返回首次排期；替换必须先于退役生效；排期在取消或回滚后再次发起不得复用旧排期。
12. 快照与恢复：Snapshot 覆盖方式、排期、替换、计数器与限制；Restore 校验魔数、版本、方式与排期的引用关系、替换与排期的归属，失败返回 ErrBadSnapshot 且现有内容不变；恢复后 MethodsAt、RetirementOf 与校验结果保持一致。

交付时给出两张对照：发起时的可用方式清点与生效时刻的清点，以及退役落地前后的方式状态；被回滚的方式必须完整回到活跃，排期只能回到 rolled_back，不能停在中间态。

## 运行方式

```bash
go test ./...
```
