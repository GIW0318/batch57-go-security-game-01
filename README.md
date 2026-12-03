# batch57-go-safety-other-01 / key_version_census

模块路径：`gsb/batch57-go-safety-other-01`
包名：`task`
实现文件：`key_version_census.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-other-01` 导入实现）

## 题面

密钥轮换到第三轮时，旧版本退役卡住了：一个版本名下的密文引用明明已经清空，退役后第二天又出现写着旧版本的密文；另一个版本在重包装刚发起、新旧双引用还没确认时，就被按空清单批准退役；还有一个版本普查完清单后清单又加了两条，退役结论却仍按旧读数放行。请在模块 `gsb/batch57-go-safety-other-01` 的文件 `key_version_census.go` 里实现包名 `task`、核心类型 `KeyVersionCensus` 的密钥版本引用普查器：每个版本在退役前必须完成密文引用普查，只有引用清单为空才允许退役，重包装生成新版本引用并保留旧引用直到确认，普查结果绑定清单代际，清单变化使退役结论失效，退役权限与结论写入审计。

公开方法签名：
NewKeyVersionCensus(cfg CensusConfig) *KeyVersionCensus
Config() CensusConfig
RegisterVersion(versionID string) (KeyVersion, error)
SetVersionPhase(versionID, phase string) (KeyVersion, error)
RegisterCiphertext(ciphertextID, versionID string) (CiphertextRef, error)
Rewrap(ciphertextID, newVersionID string) (RewrapRecord, error)
ConfirmRewrap(ciphertextID string) (RewrapRecord, error)
Census(versionID string) (CensusReport, error)
RequestRetirement(versionID string) (KeyVersion, error)
Retire(versionID string) (KeyVersion, error)
Generation() int64
Version(versionID string) (KeyVersion, bool)
References(versionID string) []CiphertextRef
Audit() []AuditEntry
RewrapRecordOf(ciphertextID string) (RewrapRecord, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 版本标识非空且唯一，新版本进入 active 阶段；重复返回 ErrVersionExists，超过版本上限返回 ErrVersionLimit，空白标识返回 ErrInvalidVersionID。
2. 只有活跃版本能接收新密文引用：RegisterCiphertext 校验密文标识非空且唯一、目标版本存在；向只解不加密、待退役或已退役版本登记返回 ErrVersionSealed，重复密文返回 ErrCiphertextExists，引用总数超过上限返回 ErrReferenceLimit。
3. 版本阶段只能从活跃转到只解不加密，其余转换一律返回 ErrPhaseConflict，未知版本返回 ErrVersionNotFound。
4. 引用清单每次变化把清单代际加一：新增引用、发起重包装、确认重包装各算一次；普查报告带当前代际与按标识升序的密文清单，报告是当时代际的只读读数，之后代际前进不改写旧报告。
5. Rewrap 把一份密文同时挂到新旧两个版本上，记录 FromVersion、ToVersion 与 pending 状态，旧引用保留到确认；目标版本必须存在且活跃，目标与当前版本相同返回 ErrInvalidCiphertext。
6. 同一密文重复发起同一目标的重包装返回原记录且不推进代际；已有未确认记录时改投别的目标返回 ErrRewrapExists，密文不存在返回 ErrCiphertextNotFound。
7. ConfirmRewrap 删除旧版本引用并把记录转为 confirmed，重复确认返回同一记录且不推进代际；没有记录返回 ErrRewrapNotFound。
8. 请求退役要求版本处于只解不加密且普查引用为零：有引用返回 ErrRetirementBlocked，相位不符返回 ErrPhaseConflict；通过后版本进入待退役，并记下当时的清单代际。
9. 真正退役要求版本处于待退役、当前代际与请求时记录一致且引用仍为零：代际已变返回 ErrCensusStale，引用非空返回 ErrRetirementBlocked，两者都不改动相位。
10. 退役请求与退役结论都写审计，批准与拒绝各一条并带版本标识、代际与是否放行；已退役版本再次退役返回 ErrPhaseConflict，也不再接受任何引用。
11. 重包装被拒绝时（目标版本已封存或密文不存在）不得留下半迁移引用，原引用、代际与密文归属保持原样。
12. 快照保存版本、阶段、引用、重包装记录、代际与审计，恢复后 Generation、References、Census 与保存时一致，损坏载荷返回 ErrBadSnapshot 且现有状态不变；同一版本的并发引用登记必须串行，代际不得重复推进。

硬约束：普查结论绑定清单代际，代际前进后旧结论失效；退役与新增引用互斥，重包装确认前新旧两份引用同时存在；版本数与引用总数有界，超限拒绝新登记而不挤掉已有引用；快照与恢复逐字段一致。交付时给出同一版本在退役请求前后与代际前进后的三份普查读数：引用数、代际、是否允许退役，并标出被拒绝的那次结论落在哪一代。

## 运行方式

```bash
go test ./...
```
