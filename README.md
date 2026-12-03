# batch57-go-safety-auth-23 / issuer_mixup_guard

模块路径：`gsb/batch57-go-safety-auth-23`
包名：`task`
实现文件：issuer_mixup_guard.go
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-23` 导入实现）

## 题面

多身份提供方的登录回调里，state 与 nonce 都正确的回调，只要换成另一家提供方签名，也能换到会话；发现元数据热更新后，用旧版本元数据发起的回调仍被接受；浏览器上下文切换提供方以后，旧提供方迟到的回调还能把新绑定核销掉。请在模块 gsb/batch57-go-safety-auth-23 的文件 issuer_mixup_guard.go 中实现包名 task、核心类型 IssuerMixupGuard 的发行方绑定守卫。

公开方法：
NewIssuerMixupGuard(cfg MixupConfig) *IssuerMixupGuard
Config() MixupConfig
SetRound(round int64)
RegisterDiscovery(issuer string, version int) (DiscoverySnapshot, error)
ActiveDiscovery(issuer string) (DiscoverySnapshot, bool)
DiscoveryOf(issuer string, version int) (DiscoverySnapshot, bool)
BeginBinding(id, contextID, issuer, stateToken, nonce string) (IssuerBinding, error)
CompleteCallback(cb Callback) (IssuerBinding, error)
SwitchIssuer(bindingID, newIssuer string) (IssuerBinding, error)
RevokeBinding(bindingID string) (IssuerBinding, error)
BindingState(bindingID string) (IssuerBinding, bool)
PendingForContext(contextID string) int
SweepExpired() int
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 发现元数据按提供方登记，版本严格递增；同一提供方保留的版本数有上限，超过拒绝登记；只有最新版本是当前版本，旧版本标记为非当前。
2. 发起绑定记录绑定标识、浏览器上下文、提供方、发现元数据版本、state、nonce 与到期轮次；绑定标识全局唯一，绑定一旦发起不得改写其提供方与元数据版本。
3. 每个浏览器上下文的待回调绑定数有上限，超限拒绝新发起；已核销、已撤销、已过期的绑定不占名额。
4. 回调必须由发起时的同一浏览器上下文提交；上下文不符按绑定不存在处理，不透露绑定是否存在。
5. 回调核销按状态收口：已撤销返回已撤销，已核销返回已核销，到达到期轮次返回已过期；过期绑定不得再核销。
6. 回调签发方必须等于绑定提供方；不一致返回提供方不符，绑定保持待回调且不建立会话。
7. state 与 nonce 必须同时匹配；任一不符返回状态不匹配，绑定保持待回调。
8. 提供方发现元数据版本在回调前被替换时，旧版本绑定按元数据过期拒绝，不能改用新版本继续。
9. 切换提供方时旧绑定撤销并新建绑定；新绑定使用新提供方与新元数据版本，旧绑定不能再被核销。
10. 撤销幂等，重复撤销返回同一状态；已核销绑定不能撤销，返回已核销；不存在的绑定返回绑定不存在。
11. 同一上下文切换提供方后，旧提供方对旧绑定的迟到回调只能得到已撤销，不能核销新绑定。
12. 同一绑定的并发回调只能有一个成功建立会话，核销与会话标识写入在同一临界区完成；快照覆盖发现版本与全部绑定，恢复原子，损坏载荷拒绝且现有状态不变。

硬约束：绑定、回调与发现元数据三处必须使用同一提供方标识与同一版本，不能按回调参数改写；同一绑定的核销与会话建立原子完成，两个提供方同时回调只能有一个成功；单上下文待回调绑定数与单提供方发现版本数都是硬上限，超限拒绝新发起。

验收：交回跨提供方回调的拒绝结果与绑定状态、发现版本替换前后旧绑定的判定，以及切换提供方后新旧绑定的核销结果；最后用本地 go test ./... 复核，15 条用例应无失败、无跳过。

## 运行方式

```bash
go test ./...
```
