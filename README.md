# batch57-go-safety-vuln-02 / patch_attestation_gate

模块路径：`gsb/batch57-go-safety-vuln-02`
包名：`task`
实现文件：`patch_attestation_gate.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-vuln-02` 导入实现）

## 题面

补丁放行门禁在制品重建后仍返回放行。记录里包管理器标记与构建清单两类补丁存在性证明都绑在重建前的摘要上，其中一份构建清单给出的补丁编号与包管理器标记并不相同，门禁却按较新的那份证明直接放行；另一个制品在人工证据作出结论后重新构建，摘要已变，旧的放行结论仍被复用，带旧补丁的制品因此进入下游。还有一处更隐蔽：一类证明被撤回后，判定仍停在放行，没有任何回落。

请在模块 `gsb/batch57-go-safety-vuln-02` 的文件 `patch_attestation_gate.go` 中实现包名 `task`、核心类型 `PatchAttestationGate` 的补丁存在性门禁。对外接口如下：

NewPatchAttestationGate(cfg GateConfig) *PatchAttestationGate
Config() GateConfig
RegisterArtifact(artifactID, digest string) (ArtifactRecord, error)
RebuildArtifact(artifactID, newDigest string) (ArtifactRecord, error)
SubmitPackagerProof(artifactID, patchID, digest string) (AttestationProof, error)
SubmitBuildProof(artifactID, patchID, digest string) (AttestationProof, error)
WithdrawProof(proofID string) (AttestationProof, error)
Evaluate(artifactID string) (Verdict, error)
SubmitManualConclusion(artifactID, digest, patchID, conclusion, reason string) (ManualConclusion, error)
Status(artifactID string) (ArtifactStatus, bool)
Evidence(artifactID string) []AttestationProof
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 制品以标识和摘要登记，两个参数都不接受空白；重复登记返回 ErrArtifactExists，数量达到 MaxArtifacts 返回 ErrArtifactLimit；新制品代际为 1。
2. 证明分两类来源，包管理器标记与构建清单。提交时必须给出制品标识、补丁编号与摘要；摘要与制品当前摘要不一致返回 ErrDigestMismatch，证明不被接受。
3. 同一来源同时只有一份有效证明；再次提交相同补丁编号按幂等处理，返回原证明；提交不同补丁编号时旧证明转为 superseded，新证明接管。
4. 两类有效证明都存在且补丁编号一致时判定为 proven，表示可以放行。
5. 只有一类证明时判定为 insufficient，原因码指出缺失来源，不放行。
6. 两类证明存在但补丁编号不同时判定为 pending_manual，原因码 source_conflict；结论记录把构建清单的补丁编号作为关注对象，但绝不放行。
7. 人工结论只能在 pending_manual 状态下提交，必须携带当前摘要、补丁编号、release 或 block 以及原因；摘要不是当前摘要返回 ErrManualDigest，状态不符返回 ErrManualNotApplicable，结论取值非法或原因空白返回 ErrInvalidManual。
8. 人工结论只对作出时的摘要有效。制品重建时代际加一，全部旧证明转为 void，人工结论清除，必须重新收集证明。
9. 重建使用与当前相同的摘要时返回 ErrSameDigest，代际、已有证明与人工结论均保持不变。
10. 撤回证明按证明编号进行，重复撤回返回同一条记录；撤回有效证明后判定回落到 insufficient；撤回后同一来源再次提交相同内容按新证明记录处理，旧记录保持已撤回。
11. 判定是只读操作，并发判定不得改变证明或结论；同一制品的证明提交、撤回与重建串行，同一来源并发提交相同内容只产生一份证明。
12. 快照覆盖制品、证明、人工结论与审计序号；恢复后判定、代际与证明状态一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：证明必须绑定当前制品摘要，重建后旧证明一律不得复用（快照/恢复）；同一制品的证明提交、撤回与重建必须串行，并发判定只读（并发/原子）；同一来源并发提交相同内容只产生一份证明，重复判定结论一致（幂等/顺序）。交付时把冲突制品在人工结论前后的两张判定摆出来：关注哪个补丁编号、何时回落、撤回哪一份证明导致回落，三列要逐行对得上。

## 运行方式

```bash
go test ./...
```
