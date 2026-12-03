# batch57-go-safety-auth-25 / session_state_beacon

模块路径：`gsb/batch57-go-safety-auth-25`
包名：`task`
实现文件：`session_state_beacon.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-25` 导入实现）

## 题面

前端轮询会话状态时，登出以后一直拿到已登录：状态串只用会话标识派生，来源与调用方变化时仍返回同一个值；权限变化重算了状态串却没有推进代次，轮询方无法区分是登出还是抖动；信标失效后同一会话标识重建，旧状态串仍能匹配。请在模块 gsb/batch57-go-safety-auth-25 的文件 session_state_beacon.go 中实现包名 task、核心类型 SessionStateBeacon 的会话状态信标。

公开接口如下：
NewSessionStateBeacon(cfg BeaconConfig) *SessionStateBeacon
Config() BeaconConfig
OpenBeacon(sessionID, callerID, origin, salt string) (BeaconRecord, error)
Advance(sessionID, changeID string) (BeaconRecord, error)
RevokeBeacon(sessionID string) (BeaconRecord, error)
Derive(sessionID, callerID, origin string) (BeaconValue, error)
Poll(sessionID, pollerID, origin string, knownGeneration uint64) (PollResult, error)
GenerationOf(sessionID string) (uint64, bool)
BeaconOf(sessionID string) (BeaconRecord, bool)
SweepInvalid() []string
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 会话标识、调用方标识、来源与盐去除空白后都不得为空，分别返回 ErrInvalidSession、ErrInvalidCaller、ErrInvalidOrigin、ErrInvalidSalt；同一会话标识只能有一个信标，重复打开返回 ErrBeaconExists，数量达到上限返回 ErrBeaconLimit。
2. 打开信标时代次为 1、状态为 derived，盐在会话存续期内固定不变；派生输入按调用方、来源、会话标识、盐、代次这一固定顺序拼接，同一代次在任何时刻都得到同一状态串。
3. 状态串是定长小写十六进制，不包含盐的明文；代次不同或盐不同必须得到不同状态串。
4. Advance 以变化标识推进代次，变化标识为空返回 ErrInvalidChange：新的变化标识使代次加一并把状态置为 rotated；同一变化标识重复提交不再推进，返回当前记录。
5. RevokeBeacon 是登出与撤销的入口：首次调用推进一次代次并把状态置为 invalidated，重复调用幂等、不再推进；失效信标不得再派生新值，返回 ErrBeaconInvalid。
6. Derive 在调用方不符时返回 ErrCallerMismatch，来源不符时返回 ErrOriginMismatch，两者都不返回状态串；未知会话返回 ErrBeaconNotFound，Advance、RevokeBeacon 与 Poll 遇到未知会话也返回 ErrBeaconNotFound。
7. Poll 只读当前代次：已知代次等于当前返回 unchanged，不等返回 changed 并带当前代次；轮询不改变代次与盐；失效信标返回 invalid 而不是旧状态；轮询方来源与信标来源不一致时按来源不符处理，不返回状态串。
8. 轮询方标识为空返回 ErrInvalidPoller；轮询方按轮询方标识与来源的组合登记，每个信标登记数达到上限返回 ErrPollerLimit，超限只拒绝新轮询方，已登记轮询方继续可用。
9. SweepInvalid 只移除失效信标，返回被移除会话标识的升序清单；未失效信标不受影响；清理后同一会话标识可以重新打开，但必须用新的盐，旧状态串不能继续匹配。
10. 快照覆盖盐、代次、状态、已应用的变化标识与轮询方登记；恢复后同一输入的派生状态串与代次完全一致；损坏载荷返回 ErrBadSnapshot 且现有内容不变。
11. 并发推进同一变化标识只允许推进一次，并发派生与轮询必须看到同一代次，不能出现代次已加一而状态串仍是旧代次的组合。

硬约束：派生输入顺序固定、输出定长，因此同一会话同一代次必须逐字节一致；代次只增不减，盐与变化标识的应用集合必须随快照完整往返；轮询方登记数设上限，超限不驱逐已登记轮询方；推进、撤销与派生在并发下必须原子。

交付时给出同一会话在登录、权限变化、登出三个节点的派生表：每个节点的代次、状态串、轮询方看到的判定；三行必须与 GenerationOf、Poll 的返回逐项对得上。

## 运行方式

在题包根目录执行：

```bash
go test ./...
```
