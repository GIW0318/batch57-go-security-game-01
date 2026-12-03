# batch57-go-safety-vuln-09 / virtual_patch_arbiter

模块路径：`gsb/batch57-go-safety-vuln-09`
包名：`task`
实现文件：`virtual_patch_arbiter.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-vuln-09` 导入实现）

## 题面

一台资产的版本落在受影响区间里，虚拟补丁规则却没有拦住请求；同一台资产提交过修复证明之后，规则还在按版本区间继续拦截；公告撤回了，规则仍然参与请求判定，审计里也查不到退场原因；规则代际推进时，已经求值的请求结果被新代际覆盖。模块 `gsb/batch57-go-safety-vuln-09` 的文件 `virtual_patch_arbiter.go`（包名 `task`，核心类型 `VirtualPatchArbiter`）负责虚拟补丁的适用窗口与退场，只用标准库。

公开接口：
NewVirtualPatchArbiter(cfg PatchConfig) *VirtualPatchArbiter
Config() PatchConfig
RegisterAdvisory(advisoryID, minVersion, maxVersion string) (Advisory, error)
AdvanceAdvisory(advisoryID string) (Advisory, error)
NarrowAdvisory(advisoryID, minVersion, maxVersion string) (Advisory, error)
WithdrawAdvisory(advisoryID, reason string) (Advisory, error)
RegisterRule(ruleID, advisoryID, minVersion, maxVersion string) (Rule, error)
ActivateRule(ruleID string) (Rule, error)
RetireRule(ruleID, reason string) (Rule, error)
RecertifyRule(ruleID string) (Rule, error)
UpdateAsset(assetID, version, digest string) (AssetState, error)
SubmitFixProof(proofID, assetID, digest string) (Proof, error)
Evaluate(requestID, assetID string) (Verdict, error)
RuleStateOf(ruleID string) (Rule, bool)
AdvisoryStateOf(advisoryID string) (Advisory, bool)
ActiveRules() []Rule
AuditRecords() []AuditRecord
AuditForRule(ruleID string) []AuditRecord
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 版本号按点分段、逐段按数字比较，段数不同时缺省段按零处理，所以 1.2 小于 1.10；空版本、空段、非数字段返回 ErrInvalidVersion；区间下界大于上界返回 ErrVersionRange。
2. 公告标识非空且唯一，区间合法，数量不超过 MaxAdvisories，代际从 1 开始；空标识返回 ErrInvalidAdvisory，重复标识返回 ErrAdvisoryExists，超限返回 ErrAdvisoryLimit。
3. AdvanceAdvisory 只把指定公告的代际加一，不改动任何已登记规则；NarrowAdvisory 只收缩公告自身的展示区间，新区间必须落在原区间内，否则返回 ErrVersionRange，两者都不触发既有规则重判；RecertifyRule 只允许对生效规则执行，把规则代际加一并重新钉住当前公告代际，已经开始求值的请求结果保持原代际不变。
4. 规则标识非空且唯一，公告必须存在且未撤回，区间合法，登记后为候选态，规则代际从 1 开始并钉住登记时的公告代际；重复标识返回 ErrRuleExists，撤回公告下登记返回 ErrAdvisoryWithdrawn，超限返回 ErrRuleLimit。
5. ActivateRule 把候选规则转入生效，重复激活幂等返回同一记录，已退场规则返回 ErrRuleState；只有生效规则参与请求判定。
6. 资产标识非空且唯一，版本合法、摘要非空，超过 MaxAssets 返回 ErrAssetLimit；已有资产可以更新版本与摘要，更新本身不改变任何规则状态。
7. SubmitFixProof 校验证明标识唯一、资产已登记、摘要非空，数量不超过 MaxProofs；证明只对摘要与其一致的资产有效，摘要不一致时不得触发任何退场。
8. 修复证明生效时，把区间覆盖该资产版本的未退场规则一次推入退场，原因记为 fix_proof 并保留区间与证明摘要；同一规则只会退场一次，重复提交不产生第二条退场审计。
9. Evaluate 要求请求标识与资产标识都非空，按资产当前版本匹配生效规则；命中且没有同摘要证明时返回阻断，判定码 blocked，并给出规则标识与两个代际；命中但有证明时返回 proof_present，未命中返回 not_affected；多条规则同时命中时取代际最高者，再相同取标识最小者。
10. RetireRule 需要非空原因，退场后规则只保留审计记录，不再参与任何判定，也不能再次激活；重复退场返回首次原因；公告撤回把所有属于它的未退场规则推入退场，原因记为 advisory_withdrawn，重复撤回不再新增审计。
11. 审计记录只增不改、序号递增，超过 MaxAudit 丢弃最旧记录；全部入口并发安全，证明提交与请求判定同一临界区串行，两个并发证明只能让同一规则退场一次；快照保留已退场规则的区间与证明摘要，恢复后不得重新参与判定，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：规则只有在区间命中且缺少同摘要证明时才生效，退场只读，代际钉住不随后续推进漂移。交付时请给出退场前后的判定清单、每条规则的退场原因与证明摘要，三者逐条对得上；最后用 `go test ./...` 复核，通过就视为完成，禁止改动测试或写死返回值。

## 运行方式

```bash
go test ./...
```
