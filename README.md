# batch57-go-safety-sys-14 / secure_exec_sanitizer

模块路径：`gsb/batch57-go-safety-sys-14`
包名：`task`
实现文件：`secure_exec_sanitizer.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-sys-14` 导入实现）

## 题面

一台带设置用户位的工具启动后仍读到了调用方注入的预加载库，脚本入口被当作普通程序执行；文件被替换后，上一次的净化结论还被继续沿用，普通程序也跟着继承了这份结论。这类特权文件拥有额外权限，启动时的环境隔离与审计一旦漏掉就会把攻击面带到子进程。请在模块 gsb/batch57-go-safety-sys-14 的文件 secure_exec_sanitizer.go 中实现包名 task、核心类型 SecureExecSanitizer 的特权启动环境净化。

关键方法签名：
NewSecureExecSanitizer(cfg SanitizerConfig) *SecureExecSanitizer
Config() SanitizerConfig
RegisterExecutable(exe Executable) (Executable, error)
Executable(path string) (Executable, bool)
ClassifyEnv(name string) string
SanitizeEnv(env []EnvVar) (SanitizedEnv, error)
Prepare(req LaunchRequest) LaunchDecision
SafeModeLatched() bool
AuditTrail() []AuditEntry
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 登记要求路径为绝对路径且不含上级目录片段，摘要为 16 到 128 位十六进制，属主非空；设置用户位与设置组位原样保留。不满足返回 ErrInvalidExecutable，重复路径返回 ErrExecutableExists，数量到顶返回 ErrExecutableLimit。
2. Prepare 是唯一判定入口，每次调用都返回判定并写一条审计，判定与审计都要能追溯到具体请求；路径未登记时拒绝，原因为 unregistered_executable，且不进入安全模式。
3. 目标是已登记且带设置用户位或设置组位的文件时，立刻进入安全模式并锁存；本次执行内不可退出，之后即使启动普通程序也按安全模式处理环境；SafeModeLatched 只读。
4. 请求摘要必须与登记摘要逐字一致，否则拒绝，原因为 digest_mismatch；请求属主与登记属主不一致时拒绝，原因为 owner_mismatch；净化结论必须与摘要一起保存，文件被替换后不得沿用旧结论。
5. 环境名按大写归一后分类：允许类只有 LANG、LC_ALL、LC_CTYPE、TZ、TERM；危险类包含 LD_PRELOAD、LD_LIBRARY_PATH、LD_AUDIT、DYLD_INSERT_LIBRARIES、DYLD_LIBRARY_PATH、PYTHONPATH、PERL5LIB、RUBYLIB、NODE_PATH、BASH_ENV、ENV、IFS、GCONV_PATH；其余为未知类。
6. 显式调用 SanitizeEnv 始终按允许清单重建，Kept 与 Removed 按名称升序排列，输入顺序不同也不能改变结果；安全模式下危险类与未知类整组剥离，同名变量以不同大小写重复出现时按同一名称整组处理，不能只删其中一个键；Prepare 在安全模式之外保持环境原样，显式调用也不改变锁存状态。
7. 安全模式下请求带非空解释器一律拒绝，原因为 script_entry；普通模式下解释器不作为拒绝理由。
8. 安全模式下非空搜索路径只能由 /usr/local/sbin、/usr/sbin、/sbin 组成，出现其他目录拒绝，原因为 untrusted_search_path；搜索路径为空视为使用默认可信路径。
9. 每条审计记录序号、路径、摘要、属主、是否放行、原因、剥离数量与安全模式标记，序号只增不减；审计条数超过上限时丢弃最旧记录。
10. 快照覆盖登记表、锁存状态、审计与序号；恢复时校验路径、摘要、条数与序号，损坏或不一致返回 ErrBadSnapshot 且现有内容不变；恢复后的净化结论只能对应快照里的摘要。

硬约束：同一环境快照的净化结果唯一且顺序固定，不读墙钟也不依赖输入顺序；安全模式一经锁存不得在本次执行内解除；净化结论绑定文件摘要，属于快照与恢复的一部分。交付时给出一次启动的判定链：目标文件、摘要、环境分类、保留与剥离清单，逐项对齐。

## 运行方式

```bash
go test ./...
```
