# batch57-go-safety-net-07 / early_data_admission

模块路径：`gsb/batch57-go-safety-net-07`
包名：`task`
实现文件：`early_data_admission.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-net-07` 导入实现）

## 题面

握手认证还没完成，同一份早期数据在第二条连接上又被按已接受处理；凭据第一次呈现后没有留下消费记录，服务重启后同一凭据还能再用；传输参数已经变化，按旧参数签发的凭据仍被放行；超过字节上限的早期数据被截成一半提交，握手完成时那一半变成了正式数据。请在模块 `gsb/batch57-go-safety-net-07` 的文件 `early_data_admission.go` 中实现包名 `task`、核心类型 `EarlyDataAdmission` 的早期数据准入：每张凭据只对一组传输参数有效，首次呈现即登记消费。

关键方法签名：
NewEarlyDataAdmission(cfg AdmissionConfig) *EarlyDataAdmission
Config() AdmissionConfig
SetNow(now time.Time)
IssueCredential(credentialID, subject, paramDigest string, lifetime time.Duration) (Credential, error)
OpenConnection(connectionID string) (Connection, error)
Present(connectionID, credentialID, paramDigest string, byteCount int) (Admission, error)
CompleteHandshake(connectionID string) (Connection, error)
FailHandshake(connectionID string) (Connection, error)
RetireCredential(credentialID string) (Credential, error)
CredentialOf(credentialID string) (Credential, bool)
ConnectionOf(connectionID string) (Connection, bool)
AdmissionOf(connectionID string) (Admission, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 凭据标识、主体、参数摘要均非空，存活期为正且不超过配置上限；缺失返回 ErrInvalidCredential，存活期越界返回 ErrInvalidLifetime，重复返回 ErrCredentialExists，数量到上限返回 ErrCredentialLimit。
2. 连接标识非空且唯一，新连接处于握手中；重复返回 ErrConnectionExists，数量到上限返回 ErrConnectionLimit。
3. 只接受握手中连接提交的早期数据；连接不存在返回 ErrConnectionNotFound，已建立或已关闭返回 ErrConnectionState，字节数非正返回 ErrInvalidData。
4. 凭据在首次有效呈现时登记为已消费，消费与早期数据接纳同一提交；重复呈现返回 ErrCredentialConsumed，不再接纳任何字节。
5. 传输参数摘要必须与签发时一致，不一致按未授权返回 ErrUnauthorized 且不消费凭据；凭据到期返回 ErrCredentialExpired，已退役返回 ErrCredentialRetired。
6. 单凭据早期数据字节数有上限，超限整段丢弃并记为已丢弃，凭据照常登记消费，返回 ErrEarlyDataLimit，不提交任何部分数据。
7. 握手完成把已接受的早期数据提交为已提交，连接进入已建立；握手失败把早期数据记为已丢弃，连接进入已关闭。
8. 握手完成与失败都是单向迁移，重复调用同一方向或反向调用返回 ErrConnectionState；没有早期数据的连接也可以正常完成。
9. 同一连接在已接纳一份早期数据后、握手完成前不接受第二份，返回 ErrHandshakePending。
10. 凭据退役可对已签发或已消费凭据执行且幂等，退役后呈现返回 ErrCredentialRetired；已提交的早期数据不受影响。
11. 凭据到期时刻与握手完成同时到达时，以呈现时记录的状态为准，只发生一次迁移；快照保留已消费凭据摘要，恢复后重复呈现仍被拒绝。
12. 快照覆盖凭据状态、连接状态与已接纳字节，恢复后查询与提交结果一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：凭据呈现与消费登记必须原子，同一凭据只能被接纳一次；传输参数摘要绑定不可绕过；每连接只接纳一份早期数据，每凭据字节数有上限；快照恢复原子生效，已消费凭据的摘要必须保留。

验收：交回两组交叉结果，一组是同一凭据在两条连接上的呈现结论与消费记录，一组是超限早期数据在握手完成前后的接纳与丢弃状态，两组都要与快照恢复后的查询一致；go test ./... 15 条全部通过，不改用例、不跳过、不按固定输入写死，只做本地内存实现。

## 运行方式

```bash
go test ./...
```
