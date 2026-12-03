# batch57-go-safety-auth-06

## 题面

多因素认证的因子登记在替换同一类型因子时留下了两个活跃因子：一次登记完成验证后，旧因子没有被退役，新因子同时写进了活跃集合，用户下一次登录挑中了旧凭据，绑定信息却已经作废。告警里同一用户同一类型出现两条活跃因子记录，旧凭据仍然可以完成认证，新凭据在管理端显示为未生效。模块把因子登记收拢为待验证、已验证、已激活三个状态，并要求同类型替换在一个迁移内完成。

范围：模块路径 gsb/batch57-go-safety-auth-06，文件 mfa_enrollment_ceremony.go，包名 task，核心类型 MfaEnrollmentCeremony，登记单类型 FactorEnrollment，因子类型 Factor，激活结果 ActivationResult，配置类型 MfaConfig。只使用标准库，时间来自 SetNow 注入的逻辑时钟，所有到期比较共用这一个时钟；登记单与因子编号由模块内部生成，调用方不传编号。

公开接口：
NewMfaEnrollmentCeremony(cfg MfaConfig) *MfaEnrollmentCeremony
Config() MfaConfig
SetNow(now time.Time)
StartEnrollment(req EnrollmentRequest) (FactorEnrollment, error)
SubmitVerification(enrollmentID, secret string) (FactorEnrollment, error)
Activate(enrollmentID string) (ActivationResult, error)
CancelEnrollment(enrollmentID string) (FactorEnrollment, error)
RetireFactor(factorID, reason string) (Factor, error)
SweepExpired() []FactorEnrollment
ActiveFactors(userID string) []Factor
ExportFactors(userID string) []Factor
EnrollmentOf(enrollmentID string) (FactorEnrollment, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 发起登记必须给出非空的用户、因子类型、绑定信息与验证口令，到期时刻必须严格晚于当前逻辑时刻；任一不满足返回 ErrInvalidEnrollment。
2. 每用户处于待验证或已验证的登记单合计不得超过 MaxPendingPerUser，达到上限返回 ErrPendingLimit，不得挤掉已有登记单。
3. 验证失败累计 Attempts；未达到 MaxVerifyAttempts 返回 ErrVerificationFailed；第 MaxVerifyAttempts 次失败把登记单置为 rejected 并返回 ErrVerifyLimit。
4. 验证成功只把登记单置为 verified，记录验证时刻与本类型当前的激活纪元，不得改动活跃因子集合。
5. 待验证或已验证登记单在到期时刻（含等于）之后提交验证，登记单置为 expired 并返回 ErrEnrollmentExpired；到期登记单保持 expired，重新发起同类型登记得到新的登记单，旧单不被覆盖。
6. 只有 verified 的登记单可以激活；激活时若本类型激活纪元已经变化，登记单置为 rejected 并返回 ErrTypeConflict。
7. 激活与旧因子退役在同一迁移完成：同用户同类型的所有活跃因子置为 retired、原因记为 replaced，新因子写入活跃集合，ActiveFactors 只保留新因子。
8. 激活后该用户活跃因子总数不得超过 MaxActiveFactors；超出返回 ErrFactorLimit，登记单保持 verified。
9. RetireFactor 只接受 active 因子，原因必填；已退役或原因为空返回 ErrFactorState，未知因子返回 ErrFactorNotFound。
10. SweepExpired 只清扫过期的 pending 与 verified 登记单，按到期时刻升序返回；已取消、已拒绝、已激活的登记单保持原状。
11. ActiveFactors 先按因子类型再按激活顺序排列；ExportFactors 含已退役因子并按激活顺序排列；两者都只包含指定用户。
12. 快照包含登记单的验证次数、验证纪元与到期时刻、因子集合、类型纪元与计数；恢复后 verified 登记单仍是 verified，不得在恢复过程中直接激活；快照字节数超过 MaxSnapshotBytes 时 Snapshot 返回 ErrSnapshotLimit，非法字节返回 ErrBadSnapshot。

硬约束：同一用户同一类型的激活必须串行且不可分割，并发激活只能有一个成功，其余返回 ErrTypeConflict；退役旧因子不得改写类型激活纪元，只有激活才推进纪元；重复提交处于终态的登记单返回 ErrEnrollmentState 且不消耗验证次数。

验收：交回 mfa_enrollment_ceremony.go 与一份同类型替换核对表，逐条写明激活与旧因子退役同迁移、类型纪元冲突、待决上限与到期清扫的触发输入和期望错误码；tests 下 15 条用例原样通过，核对表与实现有一处对不上即视为未交付。

## 运行方式

模块路径：`gsb/batch57-go-safety-auth-06`  
包名：`task`  
实现文件：`mfa_enrollment_ceremony.go`  
测试目录：`tests/`

```bash
go test ./...
```
