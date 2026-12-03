# batch57-go-safety-auth-24 / account_switcher

模块路径：`gsb/batch57-go-safety-auth-24`
包名：`task`
实现文件：`account_switcher.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-24` 导入实现）

## 题面

同一浏览器里同时开着两个账号上下文时，切换只换了界面：新上下文发出的请求仍带着上一个账号的会话凭据，后台上下文读到的缓存键也与当前上下文相互覆盖；单账号登出把整个容器清空，另一个上下文被连带关闭。请在模块 gsb/batch57-go-safety-auth-24 的文件 account_switcher.go 中实现包名 task、核心类型 AccountSwitcher 的多账号上下文隔离。

公开接口如下：
NewAccountSwitcher(cfg SwitcherConfig) *AccountSwitcher
Config() SwitcherConfig
OpenContext(containerID, accountID string) (ContextRecord, error)
SwitchCurrent(containerID, contextID string) (ContextRecord, error)
CloseContext(containerID, contextID string) (ContextRecord, error)
CloseAll(containerID string) (int, error)
CurrentContext(containerID string) (ContextRecord, bool)
IssueSession(containerID, contextID, sessionID string) (ContextRecord, error)
Sessions(containerID, contextID string) []string
OpenRequest(containerID, contextID string) (RequestTicket, error)
PutCache(containerID, contextID, key, value string) (CacheEntry, error)
ReadCache(containerID, contextID, key string) (CacheEntry, error)
Contexts(containerID string) []ContextRecord
ContextOf(containerID, contextID string) (ContextRecord, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 容器标识与账号标识去除空白后不得为空，分别返回 ErrInvalidContainer 与 ErrInvalidAccount；容器首次打开某个账号时该上下文成为当前上下文，之后新开的上下文都是后台。
2. 同一容器重复打开同一账号返回原上下文，不新建第二个，也不增加上下文计数；返回值与首次一致。
3. 上下文数量按容器计算，达到上限后新开返回 ErrContextLimit，当前上下文与已有上下文的会话都不被驱逐。
4. SwitchCurrent 只改路由目标：原当前转后台、目标转当前；容器不存在返回 ErrContainerNotFound，目标已关闭返回 ErrContextClosed，上下文不存在返回 ErrContextNotFound；切到当前上下文是幂等的空操作。
5. 单上下文关闭只影响该上下文：状态转 closed，清空它的会话与缓存，其他上下文的状态、会话与当前标记保持不变；重复关闭返回 ErrContextClosed。
6. CloseAll 逐个关闭容器内所有未关闭上下文并返回本次关闭数量，第二次调用返回零；关闭后 CurrentContext 返回 false，未知容器返回 ErrContainerNotFound。
7. 每个上下文独立持有会话：IssueSession 在上下文内登记，空白标识返回 ErrInvalidSession，重复返回 ErrSessionExists，达到上限返回 ErrSessionLimit；Sessions 按标识升序返回。
8. 缓存键按上下文分命名空间，同一字符串键在两个上下文互不可见；PutCache 覆盖同键不占新条目，条目达到上限返回 ErrCacheLimit；ReadCache 未知键返回 ErrKeyNotFound，返回结果要带上下文标识。
9. OpenRequest 在上下文内推进操作序号，返回携带上下文标识、账号标识与序号的请求记录；已关闭上下文返回 ErrContextClosed；两个上下文的序号互不影响。
10. 已发出的请求按发起时的上下文完成，切换当前上下文不改变在途请求的归属；后台上下文的缓存条目在其转后台后仍然保留。
11. 同一账号在不同浏览器容器中打开为两个独立上下文，互不复用会话与缓存；快照覆盖容器、上下文、当前标记、会话、缓存与操作序号，恢复后 CurrentContext、Sessions、ReadCache 与快照前一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：切换当前上下文与请求路由必须原子，任意时刻一个容器最多只有一个当前上下文；上下文、会话、缓存条目三层上限分别判定，超限只拒绝新请求；缓存键与操作序号必须带上下文标识，同名键不得跨上下文串读；单上下文关闭与全局关闭互不牵连。

交付时给出两个上下文的对照表：同一字符串缓存键在两边各自的取值、切换前后当前上下文、各自的操作序号；四列必须逐行对得上，关闭一个上下文后另一列不得有任何变动。

## 运行方式

在题包根目录执行：

```bash
go test ./...
```
