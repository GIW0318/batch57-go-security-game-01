# batch57-go-safety-auth-11 / federated_link_binder

模块路径：`gsb/batch57-go-safety-auth-11`
包名：`task`
实现文件：`federated_link_binder.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-11` 导入实现）

## 题面

外部身份回调接入后，同一个外部身份键先后被两个本地账号确认成功：先确认的账号下次登录时被判定为归属冲突，后确认的账号却拿到了链接；另一个账号把唯一的登录方式解绑后，登录页面直接报无可用认证方式。排查发现，首次回调没有落在待确认状态，确认动作也没有校验发起会话，解绑只数了链接条数。请在模块 gsb/batch57-go-safety-auth-11 的文件 federated_link_binder.go 里实现包名 task、核心类型 FederatedLinkBinder 的外部身份链接绑定。链接从待确认进入已生效，再进入已解绑，待确认可以取消；同一外部身份最多属于一个账号。

关键方法签名：
NewFederatedLinkBinder(cfg BinderConfig) *FederatedLinkBinder
Config() BinderConfig
SetNow(now time.Time)
RegisterAuthMethod(accountID, methodID, kind string) (AuthMethod, error)
RevokeAuthMethod(accountID, methodID string) (AuthMethod, error)
BeginLink(accountID, externalKey, sessionID string) (FederatedLink, error)
ConfirmLink(linkID, sessionID string) (FederatedLink, error)
CancelLink(linkID string) (FederatedLink, error)
UnbindLink(linkID string) (FederatedLink, error)
LinkOfExternal(externalKey string) (FederatedLink, bool)
LinksOfAccount(accountID string) []FederatedLink
RemainingAuthMethods(accountID string) []AuthMethod
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 账号通过登记本地认证方式建立；账号标识为空返回 ErrInvalidAccount，方式标识为空返回 ErrInvalidMethod，同一账号重复登记返回 ErrMethodExists；撤销方式可重复调用并返回同一记录，撤销后不再出现在剩余认证方式里。
2. 发起链接要求账号存在且至少有一个可用本地认证方式；外部身份键或会话标识为空返回 ErrInvalidLink。链接以 pending 状态登记，记录发起会话与过期时刻；同一账号对同一外部键重复发起返回原待确认链接，不产生第二条。
3. 每个账号同时保留的待确认与已生效链接合计不超过四条，同一外部身份同时存在的待确认链接不超过两条；超限分别返回 ErrLinkLimit 与 ErrPendingLimit，不覆盖已有链接。未指定时按四、二与十分钟处理。
4. 确认只能由发起会话完成，其他会话返回 ErrLinkSession 且链接保持待确认；确认成功后进入 active 并记录确认时刻，同一外部身份只能有一个已生效链接。
5. 同一链接重复确认返回首次确认记录，确认时刻不变；待确认链接可以取消，取消后进入 canceled 且不能再次确认，重复取消返回同一记录；已取消、已解绑或已过期链接再确认返回 ErrLinkState。
6. 解绑只针对已生效链接；解绑前检查账号是否仍有至少一个可用本地认证方式，外部链接本身不计入认证方式。没有则返回 ErrLastAuthMethod 并保持链接生效；解绑成功后外部键释放，其他账号可以重新发起并确认。
7. 重复解绑返回首次解绑记录与解绑时刻；对未生效链接解绑返回 ErrLinkState，未知链接返回 ErrLinkNotFound。
8. 按外部身份查询只返回已生效链接；按账号列出全部链接（含终态）并按链接标识稳定排序；剩余认证方式只列可用项并按方式标识排序。
9. 待确认链接超过过期时刻后再确认返回 ErrLinkExpired，链接转入 expired 且不建立生效链接；过期链接不占用外部身份键，也不计入待确认上限。
10. 两个账号几乎同时确认同一外部身份时，只能有一个进入已生效；另一个返回归属冲突并保留原链接，不得先解绑原链接再绑定新账号。
11. 快照覆盖认证方式、链接状态与各时刻；恢复后已生效链接、剩余认证方式与确认时刻一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：确认动作与外部键归属写入必须原子完成；同一链接的确认、取消、解绑按首次结果幂等；待确认与已生效链接受数量上限约束；快照恢复不得改写已确认时刻。验收时把同一外部身份两次确认前后的链接表和解绑前后账号剩余认证方式并排列出，两列要能互相对上。

## 运行方式

```bash
go test ./...
```
