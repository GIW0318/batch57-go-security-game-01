# batch57-go-safety-net-13 / pin_set_rotator

模块路径：`gsb/batch57-go-safety-net-13`
包名：`task`
实现文件：`pin_set_rotator.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-net-13` 导入实现）

## 题面

证书钉扎集在主钉换代时出了两次事故：备钉从未真正匹配过一次就被切换成主钉，客户端随后全部失配；交叠期已经结束，旧的钉仍被继续接受；还有一次两处入口同时发起切换，阶段被推进了两次。请在模块 gsb/batch57-go-safety-net-13 的文件 pin_set_rotator.go 里实现包名 task、类型 PinSetRotator 的钉扎集轮换裁决器，只用标准库，用逻辑 epoch 表示时间，不发起真实握手、不读系统时钟。

关键方法签名：
NewPinSetRotator(cfg RotatorConfig) *PinSetRotator
Config() RotatorConfig
SetEpoch(epoch int64) error
RegisterPinSet(setID, subject, primaryPinID, primaryDigest, primaryKind string) (PinSet, error)
AddPin(setID, pinID, digest, kind string) (Pin, error)
RecordMatch(setID, pinID string) (Pin, error)
BeginOverlap(setID string) (PinSet, error)
SwitchPrimary(setID, pinID string) (PinSet, error)
RetirePin(setID, pinID string) (Pin, error)
ExpireOverlap(setID string) (PinSet, error)
Verify(setID, digest, kind string) (VerifyResult, error)
SetOf(setID string) (PinSet, bool)
PinOf(setID, pinID string) (Pin, bool)
PinsOf(setID string) []Pin
Audit() []RotatorAuditEvent
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. RegisterPinSet 注册集合：集合标识、主体、主钉标识与摘要非空，种类只能是 spki 或 cert；集合标识重复返回 ErrSetExists，主体重复返回 ErrSubjectBound，空值返回 ErrInvalidSet 或 ErrInvalidPin，集合数超过 MaxPinSets 返回 ErrSetLimit；主钉初始为 active。
2. AddPin 只能加候选钉：集合存在；标识与摘要非空、种类合法；标识或摘要重复返回 ErrPinExists；集合已离开 proposed 返回 ErrPinState；钉数超过 MaxPinsPerSet 返回 ErrPinLimit。
3. RecordMatch 记录一次实际匹配：只对 candidate 或 matched 生效，主钉或只读钉返回 ErrPinState；匹配记录带当前 epoch，钉转为 matched；未知集合或钉返回对应错误。
4. BeginOverlap 进入交叠期：集合必须处于 proposed，已有交叠返回 ErrOverlapActive；必须至少有一个已匹配的候选钉，否则返回 ErrNotMatched；交叠长度取 1 到 MaxOverlapEpochs，配置越界返回 ErrConfig；交叠结束时刻为起始 epoch 加 OverlapEpochs。
5. 交叠期内主钉与已匹配备钉同时被接受，Verify 返回命中的钉标识、位置 primary 或 backup 与集合阶段；只按相同种类与相同摘要命中，不把公钥摘要与整证书摘要互相折算。
6. 切换主钉要求集合处于交叠期、目标钉已匹配且当前 epoch 小于交叠结束时刻；成功后新钉 active、旧主钉 readonly、集合进入 switched，重复切换返回 ErrNoOverlap。
7. 交叠结束时刻起备钉不再被接受：Verify 命中备钉返回 ErrOverlapExpired，主钉仍按原样命中；此时 SwitchPrimary 同样返回 ErrOverlapExpired。
8. ExpireOverlap 在交叠结束时刻之后可用：集合回到 proposed，未切换的备钉回到 candidate，主钉保持不变；未到结束时刻调用返回 ErrOverlapActive，非交叠期返回 ErrNoOverlap。
9. 旧钉退役：只接受 readonly 钉，退役后为 retired；重复退役返回首次记录且不推进状态；active、candidate、matched 钉退役返回 ErrPinState。
10. 集合阶段只能按 proposed、overlap、switched 推进，不允许回退到更早阶段；同一集合同一时刻只有一个交叠期。
11. 同一集合的并发切换只能有一个成功，其余返回 ErrNoOverlap，阶段只推进一次；切换与退役必须串行。
12. 快照覆盖集合阶段、各钉状态与匹配 epoch、当前 epoch 和审计事件，恢复后不跳阶段；损坏载荷返回 ErrBadSnapshot 且现有内容不变；登记、匹配、交叠、切换、退役都写入递增序号审计事件。

硬约束：切换必须建立在一次实际匹配记录之上，未匹配的备钉不得成为主钉；交叠期受上限约束，到点后备钉立即失效；同一集合并发切换只产生一个结果。

交付时给出一次完整轮换的四个阶段快照：交叠前、交叠中、切换后、旧钉退役后，每步列出主钉与备钉状态、Verify 命中位置与拒绝原因。

## 运行方式

```bash
go test ./...
```
