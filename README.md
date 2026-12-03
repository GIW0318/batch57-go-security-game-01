# batch57-go-safety-auth-09 / device_binding_binder

模块路径：`gsb/batch57-go-safety-auth-09`
包名：`task`
实现文件：`device_binding_binder.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-09` 导入实现）

## 题面

换绑之后，被盗会话仍然能完成敏感操作。追查发现三处断裂：设备被撤销时只改了设备记录，已经绑定到该设备的会话仍按原样放行；断言只校验签名，不校验签发时刻与绑定代际，截获的旧断言被直接重放；重新绑定只登记了新设备，没有要求重新认证，于是旧会话可以自己把绑定换到别人的设备上。请在模块 gsb/batch57-go-safety-auth-09 的文件 device_binding_binder.go 中实现包名 task、核心类型 DeviceBindingBinder 的设备密钥与会话绑定。

关键方法签名：
NewDeviceBindingBinder(cfg BindingConfig) *DeviceBindingBinder
Config() BindingConfig
SetNow(now time.Time)
RegisterDevice(userID, deviceID, key string) (DeviceRecord, error)
DeviceOf(deviceID string) (DeviceRecord, bool)
BindSession(userID, sessionID, deviceID string) (DeviceBinding, error)
BindingStatus(sessionID string) (DeviceBinding, bool)
IssueAuthGrant(userID, sessionID string) (AuthGrant, error)
RebindSession(userID, sessionID, deviceID, grantID string) (DeviceBinding, error)
AssertionPayload(assertion BindingAssertion) string
SignAssertion(key string, assertion BindingAssertion) string
SubmitAssertion(sessionID string, assertion BindingAssertion) (AssertionResult, error)
RevokeDevice(deviceID string) (RevokeResult, error)
ListDevices(userID string) []DeviceRecord
SessionsOfDevice(deviceID string) []DeviceBinding
QuotaOf(userID string) (DeviceQuota, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 设备按用户标识、设备标识与密钥材料的摘要登记，指纹取密钥材料 SHA-256 的十六进制小写；标识或密钥为空白返回 ErrInvalidIdentity。
2. 同一用户重复登记同一设备且指纹一致时幂等返回原记录，指纹不一致返回 ErrDeviceExists；已撤销的设备不能再次登记，返回 ErrDeviceRevoked。
3. 每用户活跃设备数有上限，达到上限拒绝新登记并返回 ErrDeviceQuota，不驱逐已登记设备；已撤销设备不占上限。
4. 一个设备已经被一个用户登记时，另一个用户再登记同一设备返回 ErrDeviceOwned，不得悄悄转移归属。
5. 会话绑定时设备必须存在、属于该用户且处于活跃，否则分别返回 ErrDeviceNotFound、ErrDeviceOwned、ErrDeviceRevoked；同一会话同一设备重复绑定幂等返回同一代际；同一会话改绑另一设备必须走重新绑定，直接绑定返回 ErrBindingState。
6. 绑定代际从 1 开始，每次重新绑定加 1；同一设备的活跃会话数有上限，达到上限返回 ErrBindingQuota。
7. 断言负载由会话标识、操作类别、签发时刻与绑定代际按固定顺序拼成，签名是对该负载做带密钥的摘要；模块提供负载渲染与签名两个入口，签名比对用恒定时间比较。
8. 断言只在签发时刻不早于当前时刻减去时效窗口、且不晚于当前时刻时有效；代际不一致返回 ErrAssertionStale，签名不符返回 ErrAssertionInvalid。
9. 同一断言只受理一次，重复提交返回 ErrAssertionReplayed；换绑之后旧设备签发的未过期断言不得再通过。
10. 设备撤销是原子的：撤销返回后该设备名下全部绑定立即失效并记录原因；此后旧会话再提交断言应返回设备已撤销，而不是断言无效。
11. 重新绑定必须携带一次性认证凭据：凭据绑定用户与会话、带绝对到期、使用一次即作废；凭据无效、过期或已用返回 ErrGrantInvalid；签发凭据要求该会话已有绑定，否则返回 ErrBindingNotFound；换绑成功后代际递增并回到生效。
12. 快照覆盖设备指纹与密钥材料、撤销标记、绑定代际、凭据与已受理断言摘要；恢复后已撤销设备仍是已撤销、绑定仍是失效，不得因记录缺失被当成新设备；载荷损坏返回 ErrBadSnapshot 且现有内容不变。

硬约束：撤销、绑定与断言核验三者互斥，撤销重复调用幂等并返回首次撤销时刻与本次新失效的绑定数；断言受理只认当前代际；设备数与单设备会话数封顶且不驱逐；快照恢复必须保留撤销与代际。交付时把一台设备从登记、绑定、撤销到换绑的四条记录并排列出，每条的代际、状态、失效原因与撤销时刻要前后对得上；再给出撤销前后两次断言核验的结果与拒因。

## 运行方式

```bash
go test ./...
```
