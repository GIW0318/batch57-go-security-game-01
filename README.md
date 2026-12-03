# batch57-go-safety-vuln-04 / sbom_subject_binder

模块路径：`gsb/batch57-go-safety-vuln-04`
包名：`task`
实现文件：`sbom_subject_binder.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-vuln-04` 导入实现）

## 题面

制品重新构建之后，漏洞判定仍在用旧的组件清单：一份主题摘要已经对不上的 SBOM 被当成了当前清单，另有两份同摘要的文档同时参与判定，扫描结论在两次运行之间来回跳。审计记录里还能看到，重建前的绑定仍然能被查询成当前清单，历史条目也没有只读标记，无法说明某个组件究竟来自哪一代制品。请在模块 `gsb/batch57-go-safety-vuln-04` 的文件 `sbom_subject_binder.go` 里实现包名 `task`、核心类型 `SbomSubjectBinder` 的主题摘要绑定器，只用标准库。

公开方法签名：
NewSbomSubjectBinder() *SbomSubjectBinder
RegisterArtifact(artifactID, digest string) (Artifact, error)
RebuildArtifact(artifactID, newDigest string) (Artifact, error)
SubmitSBOM(sbomID, artifactID string, subjects []string, generation int, components []string) (Binding, error)
CurrentBinding(artifactID string) (Binding, bool)
CurrentComponents(artifactID string) ([]string, bool)
History(artifactID string) []Binding
PendingBindings() []Binding
BindingState(sbomID string) (Binding, bool)
ArtifactState(artifactID string) (Artifact, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 制品标识与摘要都不得为空，重复登记返回 ErrArtifactExists；新制品代际为 1，摘要原样保存。
2. 重建必须给出不同的新摘要，相同摘要返回 ErrSameDigest，空摘要返回 ErrInvalidDigest，未知制品返回 ErrArtifactNotFound；重建把制品代际加一，并把该制品名下的全部绑定转为历史态，历史绑定只读且不再参与判定。
3. SubmitSBOM 要求 SBOM 标识非空、主题列表非空且每项非空、代际不小于 1，否则返回 ErrInvalidSBOM；未知制品返回 ErrArtifactNotFound。
4. 主题列表的第一项是主主题，只有主主题与制品当前摘要一致时绑定才是参与判定的候选；不一致的绑定进入待归属态，只做记录，不进入当前清单。
5. 同一制品同一代际只能有一份绑定：重复提交相同主主题返回已有绑定，主主题不同返回 ErrGenerationConflict；同一 SBOM 标识再次提交时，只有制品、代际与主主题都相同才返回原绑定，否则返回 ErrGenerationConflict。
6. 同一制品同代际有多份候选时只有代际最大的一份处于当前态，其余候选转为被替代态；较小代际的绑定即使后提交也不会成为当前清单。
7. CurrentBinding 只返回当前态绑定；CurrentComponents 返回该绑定的组件列表并保持声明顺序；制品重建后两者都不再返回旧内容。
8. History 只列历史态绑定，按代际从大到小排序，同代际按 SBOM 标识升序；PendingBindings 只列待归属绑定，先按制品标识再按 SBOM 标识升序。
9. BindingState 与 ArtifactState 按标识查询，未知标识返回 false；所有返回的绑定都不得与内部状态共享切片。
10. 快照保存制品与绑定，恢复后当前态、待归属与历史态逐项一致，组件顺序不变；损坏载荷返回 ErrBadSnapshot 且现有内容不变。
11. 并发提交同一制品同一代际的不同 SBOM 只能产生一份绑定，所有调用返回同一个结果。
12. 待归属绑定不占用当前清单，也不会因为之后出现同摘要绑定而被删除，仍按原样保留可供审计。

硬约束：主题摘要与制品当前摘要的绑定是唯一入口，重建后所有旧绑定一次性转历史；同代际只允许一份绑定且按代际择优；历史与待归属只读可查。交付时请给出重建前后的两份组件清单，标明每份 SBOM 的主主题、代际、绑定状态与来源制品代际，与 History 与 PendingBindings 的输出逐行对应。

## 运行方式

```bash
go test ./...
```
