# batch57-go-safety-auth-22 / jit_provisioning_gate

模块路径：`gsb/batch57-go-safety-auth-22`
包名：`task`
实现文件：jit_provisioning_gate.go
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-22` 导入实现）

## 题面

联邦认证登录回调里，未验证的邮箱域也能即时建号；一个已注销的外部主体换了个签发方又来登录，系统把它当成新用户重新建号；管理员手工修正过的显示名，在下一次登录后被外部资料覆盖。请在模块 gsb/batch57-go-safety-auth-22 的文件 jit_provisioning_gate.go 中实现包名 task、核心类型 JitProvisioningGate 的即时开户闸门。

公开方法：
NewJitProvisioningGate(cfg JitConfig) *JitProvisioningGate
Config() JitConfig
SetRound(round int64)
ClaimDomain(tenantID, domain string) (DomainClaim, error)
VerifyDomain(tenantID, domain string) (DomainClaim, error)
RevokeDomain(tenantID, domain string) (DomainClaim, error)
DomainClaimOf(tenantID, domain string) (DomainClaim, bool)
Login(tenantID, issuer, subject, email string, emailVerified bool) (LoginResult, error)
UpdateProfile(tenantID, issuer, subject, displayName string, sourceVersion int) (JitAccount, bool, error)
CloseAccount(tenantID, issuer, subject string) (SubjectTombstone, error)
TombstoneOf(tenantID, issuer, subject string) (SubjectTombstone, bool)
AccountOf(tenantID, issuer, subject string) (JitAccount, bool)
CountAutoProvisioned(tenantID string) int
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 域声明按租户登记，域名归一化为小写并去空白；同一租户同一域只能声明一次，单租户声明数有上限；声明只代表租户主张，不代表已验证。
2. 声明初始未验证，验证后才算归属，撤销把验证状态清掉；撤销只影响后续自动开户，已建号主体仍按既有账号登录，不再回查域声明。
3. 登录先归一化外部主体，由租户、签发方、主体三者共同确定；命中墓碑返回主体已注销，不建号。
4. 既有账号直接返回，不重复建号；账号标识由模块分配，首次建号写入即时开户来源与域名标记。
5. 新主体自动开户要求邮箱域属于当前租户且声明已验证；域未声明或未验证都拒绝，不按邮箱后缀猜测归属。
6. 外部凭据的断言未验证邮箱时按未验证处理并拒绝自动开户，不能凭域名匹配放行。
7. 同一邮箱域被两个以上租户以已验证声明同时持有时，自动开户拒绝并报告域归属不唯一，不能任选一家。
8. 单租户自动开户数有上限，超限拒绝建号；拒绝路径不得绕过域校验，也不得提前占用账号标识。
9. 资料更新只应用比本地版本新的来源版本；旧版本返回未更新并保持本地内容，本地管理员修正不被覆盖。
10. 已注销账号拒绝资料更新并返回账号已注销；注销写入墓碑并记录逻辑轮次，重复注销返回第一次的墓碑，不产生第二条记录。
11. 同一外部主体的并发首次登录只能产生一个账号，墓碑判定与建号在同一临界区完成；已有账号的并发登录返回同一账号。
12. 快照覆盖声明、账号、墓碑与序号；恢复原子，损坏载荷返回错误且现有内容不变。

硬约束：同一外部主体的首次登录并发建号只能有一个成功，墓碑判定与建号原子完成；重复登录幂等返回既有账号，资料更新按来源版本单调前进；单租户自动开户数与域声明数都是硬上限，超限一律拒绝而不是放宽校验。

验收：交回域声明验证前后的开户结果、注销后同一主体再次登录的墓碑判定、资料版本新旧两次更新的本地内容，以及并发首次登录后自动开户计数与墓碑查询的终值；以本地 go test ./... 的 15 条用例全绿为准。

## 运行方式

```bash
go test ./...
```
