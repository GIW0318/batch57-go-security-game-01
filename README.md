# batch57-go-safety-vuln-01 / advisory_applicability_filter

模块路径：`gsb/batch57-go-safety-vuln-01`
包名：`task`
实现文件：`advisory_applicability_filter.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-vuln-01` 导入实现）

## 题面

漏洞公告的适用性判定最近连续出现偏差：一份只影响特定运行环境的公告，被一条没有证据来源的排除直接标成不受影响；一个资产改了构建变体后，旧的判定结论仍被沿用；第三份公告配了运行环境、架构、构建变体三类排除，资产只满足一类就被放行。请在模块 `gsb/batch57-go-safety-vuln-01` 的文件 `advisory_applicability_filter.go` 里实现包名 `task`、核心类型 `AdvisoryApplicabilityFilter` 的公告适用性判定器：版本区间命中之后还要叠加三类排除，每条排除必须绑定证据来源与证据版本，资产配置或证据换代要把结论推回待重判，旧结论只读保留，判定策略版本随结论进入审计。

公开方法签名：
NewAdvisoryApplicabilityFilter(cfg FilterConfig) *AdvisoryApplicabilityFilter
Config() FilterConfig
RegisterAdvisory(advisoryID, component, minVersion, maxVersion string) (Advisory, error)
RegisterAsset(assetID, component, version, runtime, arch, buildVariant string) (Asset, error)
UpdateAsset(assetID, version, runtime, arch, buildVariant string) (Asset, error)
AddExclusion(advisoryID, exclusionID, kind, value string) (Exclusion, error)
BindEvidence(advisoryID, exclusionID, evidenceID string, version int) (Exclusion, error)
SetPolicyVersion(version int) error
Evaluate(assetID, advisoryID string) (Verdict, error)
VerdictOf(assetID, advisoryID string) (Verdict, bool)
History(assetID, advisoryID string) []Verdict
Pending() []PendingItem
AssetOf(assetID string) (Asset, bool)
AdvisoryOf(advisoryID string) (Advisory, bool)
Exclusions(advisoryID string) []Exclusion
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 公告标识非空且唯一，组件与起止版本必填；版本按点分数字段比较，非法或起止颠倒返回 ErrInvalidVersion，重复返回 ErrAdvisoryExists，到顶返回 ErrAdvisoryLimit；区间两端都算命中。
2. 资产标识唯一，组件与版本合法、运行环境与架构非空，构建变体可空；重复返回 ErrAssetExists，到顶返回 ErrAssetLimit；UpdateAsset 改写配置并让资产修订号加一，未知资产返回 ErrAssetNotFound。
3. 排除只接受 runtime、arch、build_variant 三类，值去空白转小写保存；类型非法或值为空返回 ErrInvalidExclusion，同一公告同一类型同一值重复返回 ErrExclusionExists，超过每公告上限返回 ErrExclusionLimit；Exclusions 按三类固定顺序返回。
4. 每条排除绑定证据来源与证据版本，证据标识为空或版本小于 1 返回 ErrInvalidEvidence；未绑定证据的排除不生效，重新绑定把公告修订号加一并让已出结论进入待重判。
5. 判定先比组件：不同直接判不受影响，原因 component_mismatch；相同再比版本区间，区间外判不受影响、原因 version_out_of_range，区间内进入排除检查并记 version_in_range。
6. 排除按三类固定顺序检查：某类登记了排除值时，资产该项须与其中一个值相同且该值已绑定证据；无匹配值判受影响、原因 exclusion_mismatch，有匹配值却都缺证据判受影响、原因 exclusion_missing_evidence，未满足的类型写入 BlockedBy。
7. 任一类未满足保持受影响，全部已登记的类满足才判不受影响、原因 excluded；同一资产同时命中同一类的两个值时，结论只取决于该类是否整体满足，不记录具体命中项。
8. 结论记录资产修订号、公告修订号与判定策略版本，并带由策略版本与已绑定证据算出的摘要；同一输入重复判定返回逐字段相同的结论且不追加历史。
9. 资产配置、证据或策略版本变化让结论失效：Pending 按资产标识与公告标识稳定排序列出待重判项，原因为 asset_changed、evidence_changed、policy_changed；策略版本小于 1 返回 ErrInvalidPolicy。
10. 重判产生新修订号，旧结论标为 Superseded 只读保留，Status 与证据摘要不回写；History 按修订号升序返回。
11. 证据换代只让本公告的结论待重判，其他公告的结论保持有效。
12. 快照覆盖公告、资产、排除、证据、策略版本与结论历史，恢复后 VerdictOf、Pending、History 与保存时一致，损坏载荷返回 ErrBadSnapshot 且状态不变；同一组输入的并发判定必须串行，所有调用拿到同一份结论且只产生一条历史。

硬约束：排除必须绑定证据并按版本换代，无证据不排除；结论绑定资产与公告修订号及策略版本，只读历史不得回写；Pending 排序与证据摘要可重放；公告、资产与每公告排除条数均有上限，超限拒绝新登记。交付时给出同一资产在初次命中、补齐证据、改构建变体三组输入下的 Status、Reason 与 BlockedBy，并与历史修订号对应。

## 运行方式

```bash
go test ./...
```
