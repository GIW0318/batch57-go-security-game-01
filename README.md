# batch57-go-safety-other-03 / drift_baseline_inheritance

模块路径：`gsb/batch57-go-safety-other-03`
包名：`task`
实现文件：`drift_baseline_inheritance.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-other-03` 导入实现）

## 题面

安全基线换代后，一批资产的漂移结论仍停在旧值：环境层把组织层已经禁用的弱协议重新放开，合成结果取了更松的一档；某条漂移项被例外覆盖后，同资产的其它漂移项也一起消失；类别基线换代后，旧的例外仍在生效，资产面板显示已合规。请在模块 `gsb/batch57-go-safety-other-03` 的文件 `drift_baseline_inheritance.go` 中实现包名 `task`、核心类型 `DriftBaselineInheritance` 的分层基线漂移判定。

公开方法签名：
NewDriftBaselineInheritance(cfg DriftConfig) *DriftBaselineInheritance
Config() DriftConfig
SetTick(tick int64) error
RegisterControl(key string, ladder []string) error
SetLayerValue(layer, scope, key, value string) error
LayerValue(layer, scope, key string) (string, bool)
RegisterAsset(assetID, environmentID, classID string) error
Compose(assetID string) (EffectiveBaseline, error)
EvaluateDrift(assetID string, observed map[string]string) (DriftReport, error)
GrantException(driftID string, expiresAt int64) (Exception, error)
RevokeException(exceptionID string) (Exception, error)
ExceptionStatus(exceptionID string) (Exception, bool)
RotateBaseline(classID string, values map[string]string) (RotationResult, error)
Report(assetID string) (DriftReport, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 控制键必须先登记取值阶梯，阶梯从松到严排列且至少两档，重复值、空值、空键都返回 ErrInvalidControl；同键重复登记返回 ErrControlExists；控制键数量到上限返回 ErrControlLimit。
2. 层只有组织、环境、资产类别三种，其它值返回 ErrInvalidLayer；组织层作用域只接受空串或 org，其它返回 ErrInvalidScope；环境与类别层作用域不能为空。取值不在阶梯内返回 ErrInvalidValue。
3. 资产登记绑定环境与资产类别，三者都不能为空，重复返回 ErrAssetExists，数量到上限返回 ErrAssetLimit。
4. 有效基线按组织层、环境层、类别层三层合成，同一控制键取阶梯序号最大的一档，也就是最严的一档；下层给出的更松取值不得覆盖上层。只出现在部分层的键照常进入结果，三层都没有的键不出现。
5. 合成结果带类别修订号与每个键的严格度序号；同样的层取值重复合成必须得到完全相同的结果。
6. 漂移评估以观察值与有效基线逐键比较，观察值缺失也算不一致，多余观察键忽略；漂移项按控制键字典序排列，标识由资产标识与控制键拼成，并带本次评估的修订号。
7. 漂移项初始为 active；只有覆盖该单项、未过期且修订号与当前类别修订一致的有效例外，才把它置为 excepted。
8. 例外按绝对逻辑刻度到期：授权时给出的到期刻度不得早于或等于当前刻度，否则返回 ErrExceptionPast；到期后状态为 expired，下一次评估时该漂移项回到 active。同一漂移项已有有效例外时再授权返回 ErrExceptionFound。
9. 例外只覆盖单条漂移项，同资产的其它漂移项不受影响；撤销是幂等的，重复撤销返回同一个 revoked 记录。
10. 类别基线换代先递增修订号并整体替换该类别取值，受影响资产的旧报告标记为过期，旧漂移项失效，旧例外转为 invalidated 并列入结果；换代后必须重新评估才能得到新结论。
11. 到期与换代发生在同一刻度时，先按到期处理，已到期的例外不进入新基线的重算。
12. 快照覆盖控制键、三层取值、资产、类别修订、报告与例外；恢复后合成与报告必须一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：同层合成结果唯一且只许收窄；漂移结论绑定基线修订快照；例外只对单项生效并带绝对到期；换代后旧结论立即失效。交付时给出换代前后同一资产的漂移项、例外状态与修订号，两列必须逐条对得上。

## 运行方式

```bash
go test ./...
```
