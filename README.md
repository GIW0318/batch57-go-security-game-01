# batch57-go-safety-vuln-13 / fix_regression_attestor

模块路径：`gsb/batch57-go-safety-vuln-13`
包名：`task`
实现文件：`fix_regression_attestor.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-vuln-13` 导入实现）

## 题面

同一漏洞实例在两次验证之间出现了互相矛盾的结论：测试套件修订号已经变化，旧的通过结论仍被当成当前有效；一次失败提交后，实例停在已验证状态，失败证据被后一次通过覆盖；补丁摘要换掉以后，系统仍按旧摘要返回已验证。实例状态、结论有效性与失败证据三条线互相对不上，同一补丁在不同时间得到不同判定。请在模块 `gsb/batch57-go-safety-vuln-13` 的文件 `fix_regression_attestor.go` 中实现包名 `task`、核心类型 `FixRegressionAttestor` 的修复回归证据器。

关键方法签名：
NewFixRegressionAttestor(cfg AttestorConfig) *FixRegressionAttestor
Config() AttestorConfig
OpenInstance(instanceID, patchDigest string) (Instance, error)
SetPatchDigest(instanceID, digest string) (Instance, error)
SetSuiteRevision(instanceID, revision string) (Instance, error)
SetArtifactDigest(instanceID, digest string) (Instance, error)
BeginVerification(instanceID string) (Instance, error)
SubmitEvidence(instanceID, key string, evidence Evidence) (Verdict, error)
InstanceOf(instanceID string) (Instance, bool)
Conclusion(instanceID string) (Conclusion, bool)
History(instanceID string) []Conclusion
FailedEvidence(instanceID string) []Evidence
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 实例标识与补丁摘要非空，重复实例返回 ErrInstanceExists，空白标识返回 ErrInvalidInstance，空白摘要返回 ErrInvalidDigest，数量到上限返回 ErrInstanceLimit；新实例为 open。
2. 实例状态只走 open、待验证、已验证三种；BeginVerification 把 open 推进到待验证，待验证重复调用返回原状态，已验证调用返回 ErrInstanceState。
3. 提交证据只在待验证态可用；open 或已验证返回 ErrInstanceState，未知实例返回 ErrInstanceNotFound，空键返回 ErrInvalidKey。
4. 补丁摘要、测试套件修订、制品摘要三者都必须非空且与实例当前值逐一相等，任一不匹配返回 ErrEvidenceMismatch，不写结论、不改状态。
5. 三摘要匹配且结果通过时实例进入已验证，结论同时绑定三个摘要与提交序号，成为当前唯一有效结论。
6. 三摘要匹配但结果失败时实例回到 open，失败证据按提交顺序保留，Detail 不覆盖；历史中的通过结论保留可查。
7. 已验证后任一摘要更新（补丁、套件或制品）都让当前有效结论失效并把实例推回待验证，失效原因按哪一项变化区分；相同值重复设置不失效。
8. 同一实例的生效结论至多一条；失效结论只读保留在 History，Conclusion 只返回仍有效且通过的结论。
9. 证据键做幂等：同键同载荷返回第一次的结论序号与状态，不新增记录；同键不同载荷返回 ErrEvidenceConflict；不同键在已验证态提交返回 ErrInstanceState。
10. 每实例证据总条数受上限约束，超出返回 ErrEvidenceLimit；失败证据条数与结论条数分别可查，查询结果与实际提交次数一致。
11. 测试套件修订号相同但用例集合变化时，按同一修订处理，不单独失效；失败后重新提交通过且三摘要未变时，可再次进入已验证，旧失败证据仍保留。
12. 快照覆盖实例状态、三摘要、结论、失败证据与证据键；恢复后结论有效性与键绑定一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：结论必须同时绑定三个摘要，任一变化立即失效；失败重开与证据留存原子完成；同一证据键只产生一条结论。交付时请给出「摘要变化前后」的结论有效性表和「失败重开前后」的证据清单，逐项对上，不得修改测试或按固定输入写死。

## 运行方式

```bash
go test ./...
```
