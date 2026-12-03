# batch57-go-safety-auth-30 / client_registration_registry

模块路径：`gsb/batch57-go-safety-auth-30`
包名：`task`
实现文件：`client_registration_registry.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-30` 导入实现）

## 题面

一个动态调用方在停用后重新提交注册，拿到了新的密钥并顶替了原调用方的标识；另一个调用方在待验证阶段被重复提交，出现了两条注册单；还有一次激活应答在传输中丢失，调用方反复查询注册状态，每次都拿到明文密钥。请在模块 `gsb/batch57-go-safety-auth-30` 的文件 `client_registration_registry.go` 里实现包名 `task`、核心类型 `ClientRegistrationRegistry` 的调用方注册与密钥发放。

关键方法签名：
NewClientRegistrationRegistry(cfg RegistryConfig) *ClientRegistrationRegistry
Config() RegistryConfig
SetNow(now time.Time)
CheckMetadata(meta ClientMetadata) MetadataReport
Register(tenantID, clientID string, meta ClientMetadata) (ClientRegistration, error)
Activate(clientID string) (Activation, error)
Authenticate(clientID, secret string) (ClientSession, error)
Disable(clientID string) (ClientRegistration, error)
Reinstate(clientID string) (Activation, error)
Seal(clientID string) (ClientRegistration, error)
StatusOf(clientID string) (ClientRegistration, bool)
TenantClients(tenantID string) []ClientRegistration
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 租户标识与调用方标识都不能为空，元数据必须通过校验；空租户返回 ErrInvalidTenant，空标识返回 ErrInvalidClient，元数据不合格返回 ErrInvalidMetadata，单租户注册单数到上限返回 ErrTenantLimit 且不删除已有记录。
2. CheckMetadata 返回 Problems 列表：名称缺失 client_name_required，回调地址缺失 redirect_uri_required，回调地址非法 redirect_uri_invalid，非回环的 http 地址 redirect_uri_insecure，回调地址数超限 redirect_uri_limit，重复项为 duplicate_redirect_uri、duplicate_grant_type、duplicate_auth_method，授权类型缺失或未知为 grant_type_required、grant_type_unknown，认证方式缺失或未知为 auth_method_required、auth_method_unknown；只有 Problems 为空时 Valid 为真。
3. 授权类型只允许 authorization_code 与 client_credentials，认证方式只允许 client_secret_basic、client_secret_post、private_key_jwt；回调地址必须是 https，只有 127.0.0.1、localhost 与 ::1 允许 http。
4. 提交注册只创建 pending 记录：代际为零、不持有任何密钥材料；已在 pending 或 active 的标识再次提交返回 ErrClientExists，不能产生两条注册单。
5. 激活只接受 pending 记录：重新校验元数据后发放密钥，明文只在这次 Activation 应答里出现一次，记录只保存摘要；对 active、disabled 或 sealed 再次激活返回 ErrClientState，未知标识返回 ErrClientNotFound。
6. 查询注册状态只返回记录与摘要，不返回明文；激活应答丢失后重新查询不能补发明文密钥。
7. 认证按状态失败关闭：pending 返回 ErrClientPending，disabled 返回 ErrClientDisabled 且不建立会话，sealed 返回 ErrClientSealed，密钥与摘要不符返回 ErrSecretMismatch；只有 active 且摘要匹配才返回会话。
8. 停用把 active 或 pending 记录置为 disabled 并记录停用时刻，重复停用返回同一条记录；停用后的标识进入封存，同一标识重新注册返回 ErrClientSealed。
9. 恢复只接受 disabled 记录：生成下一代密钥并只返回一次明文，ReinstateCount 加一，旧密钥立即失效；目标代际超过配置上限返回 ErrGenerationLimit 且记录保持 disabled。
10. 封存是终态：disabled 或 pending 可以封存，封存后不能恢复、不能被重新注册，重复封存返回同一条记录；active 记录必须先停用。
11. 快照保存记录状态、代际、摘要、元数据、时刻与时钟；恢复后状态与代际逐项一致，已停用或已封存的标识不得回到 pending，损坏载荷返回 ErrBadSnapshot 且现有内容不变。
12. 同一标识的注册、激活、停用与恢复必须串行，不能出现两条注册单或两个代际同时生效；已停用与已封存记录保留在租户列表里供审计，不因数量上限被删除。

硬约束：同一标识的提交按标识串行且幂等，重复提交不重复发放密钥；单租户注册单数、回调地址数与密钥代际数都有上限；快照与恢复保留状态和摘要，恢复后已停用或已封存标识不能回到待验证。

交付时列出一条注册单从 pending 到 active、disabled、sealed 的四段状态与每次发放的代际和摘要变化，并给出未激活、已停用、密钥不符三种认证的返回码；每条状态迁移与返回码必须与代码行为一致。

## 运行方式

```bash
go test ./...
```
