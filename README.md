# batch57-go-safety-auth-08 / totp_step_guard

模块路径：`gsb/batch57-go-safety-auth-08`
包名：`task`
实现文件：`totp_step_guard.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-08` 导入实现）

## 题面

同一份认证凭据里的六位码在两次登录里都被接受，第二次距第一次只隔了几秒；另一个账号把系统时间往前拨了一步，较早步号的码又被放行，水位看起来从来没有前进。守卫按服务器当前步号推进水位，而不是按实际匹配的步号，相邻步号的合法码反而被误拒。请在模块 `gsb/batch57-go-safety-auth-08` 的文件 `totp_step_guard.go` 里实现包名 `task`、核心类型 `TotpStepGuard` 的动态口令步进守卫。

关键方法签名：
NewTotpStepGuard(cfg TotpConfig) *TotpStepGuard
Config() TotpConfig
RegisterFactor(factorID, subjectID string) (OtpFactor, error)
ProvisionCode(factorID string, step int64) (string, error)
Submit(factorID, code string, at time.Time) (OtpResult, error)
Watermark(factorID string) (StepWatermark, bool)
LockFactor(factorID string) (OtpFactor, error)
UnlockFactor(factorID string) (OtpFactor, error)
RetireFactor(factorID string) (OtpFactor, error)
FactorsOf(subjectID string) []OtpFactor
FactorStateOf(factorID string) (OtpFactor, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 因子标识与主体标识去空白后都必须非空且因子标识唯一；空标识返回 ErrInvalidFactor，重复返回 ErrFactorExists，因子数达到上限返回 ErrFactorLimit。新因子为活跃状态，水位为负一。
2. 每个因子按标识与步号派生六位码值，同一因子同一步号结果稳定；负步号返回 ErrInvalidStep，未知因子返回 ErrFactorNotFound。
3. 步号由传入时刻按固定步长整除得到，所有判断只用这一个时刻，不读取本机时钟。
4. 提交时在服务器步号前后各 ProbeSpan 步内寻找码值匹配，取距离最近的一步，距离相同取较小步号；没有匹配返回 ErrCodeMismatch，水位与漂移计数不变，探测范围按步数计。
5. 匹配步号落在容差窗口内且严格大于水位时接受，水位推进到该匹配步号，而不是服务器当前步号，接受计数加一并清零连续漂移。
6. 匹配步号不大于水位时返回 ErrStepUsed，水位不变；同一码重复提交第二次必须失败。
7. 向前容忍一个步号时，先接受较晚步号的码，随后提交较早步号的码仍返回 ErrStepUsed，不能被放行。
8. 匹配步号超出容差窗口但在探测范围内时记为漂移，连续漂移达到上限的那一次仍返回 ErrStepDrift，同时把因子置为锁定；后续提交返回 ErrFactorLocked。
9. 锁定因子即使收到当前步号的正确码也拒绝，解锁只能通过显式动作，解锁后水位保持原值。
10. 同一码在窗口内被两个账号使用时，两个因子各按自己的水位判定，水位不共享，也不能互相推进。
11. 退役因子拒绝提交、锁定与解锁，重复退役幂等；退役是终态，不能再回到活跃，也不能被重新登记，退役后水位仍可查询。
12. 快照保存全部因子的状态、水位、接受计数与漂移计数；恢复后水位一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：确定性，步号与匹配只用调用方传入的时刻；并发提交同一因子的同一码只允许一次接受，水位推进与判定必须原子完成；容差跨度、探测跨度与连续漂移次数都有上限，超限锁定因子而不是无限放宽；快照恢复要保留水位与漂移计数。错误码除上面列出的以外不再增加。交付时按因子列出水位、接受次数与连续漂移次数，并给出锁定前后的提交结果。

## 运行方式

```bash
go test ./...
```
