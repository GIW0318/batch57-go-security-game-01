# batch57-go-safety-auth-05

## 题面

同一台设备连续两次登记通行密钥，第二条凭据落库后才发现用户句柄已经被另一个账号占用；另一个租户里已登记的凭据编号被原样再次注册成功；已取消的仪式拿原挑战提交，仍然写入了新凭据。登记仪式负责从挑战签发到凭据落库的全过程，签发阶段只产生待决记录。请重做通行密钥登记仪式模块，路径 gsb/batch57-go-safety-auth-05，文件 passkey_registration_ceremony.go，包名 task，核心类型 PasskeyRegistrationCeremony，只用标准库。

公开接口如下：
- NewPasskeyRegistrationCeremony(cfg CeremonyConfig) *PasskeyRegistrationCeremony
- (c *PasskeyRegistrationCeremony) Config() CeremonyConfig
- (c *PasskeyRegistrationCeremony) SetTick(tick int)
- (c *PasskeyRegistrationCeremony) Tick() int
- (c *PasskeyRegistrationCeremony) BeginRegistration(userID, tenantID, browserContext string) (Ceremony, error)
- (c *PasskeyRegistrationCeremony) SubmitRegistration(ceremonyID, credentialID, userHandle string) (Credential, error)
- (c *PasskeyRegistrationCeremony) CancelCeremony(ceremonyID string) (Ceremony, error)
- (c *PasskeyRegistrationCeremony) SweepExpired() int
- (c *PasskeyRegistrationCeremony) LookupHandle(userHandle string) (Credential, bool)
- (c *PasskeyRegistrationCeremony) LookupCredential(credentialID string) (Credential, bool)
- (c *PasskeyRegistrationCeremony) UserCredentials(userID string) []Credential
- (c *PasskeyRegistrationCeremony) CeremonyStateOf(ceremonyID string) (Ceremony, bool)
- (c *PasskeyRegistrationCeremony) Exclusions(ceremonyID string) ([]string, error)
- (c *PasskeyRegistrationCeremony) Snapshot() ([]byte, error)
- (c *PasskeyRegistrationCeremony) Restore(data []byte) error

行为与边界：
1. BeginRegistration 签发仪式并绑定用户、租户与浏览器上下文，三者任一为空返回 ErrInvalidCeremony；签发时记录当前 tick 与到期 tick，状态为待提交，签发只产生待决记录，不写入凭据索引与句柄归属。
2. 每个用户的待决仪式数达到配置上限时返回 ErrPendingLimit；单租户的凭据数达到上限时在签发阶段返回 ErrTenantLimit，已落库凭据一律保留，不因超限被删除。
3. 仪式存活期按 tick 计，当前 tick 达到到期 tick 即视为过期；过期仪式提交返回 ErrCeremonyExpired，并保留仪式记录供查询，过期仪式不占待决仪式数。
4. 提交必须带仪式编号、凭据编号与用户句柄，仪式编号为空返回 ErrInvalidCeremony，另两者为空返回 ErrInvalidCredential；未知仪式返回 ErrCeremonyNotFound；校验顺序为先仪式状态、再凭据索引、再句柄归属、最后租户上限，失败即返回且不写记录。
5. 已取消的仪式提交返回 ErrCeremonyState，即使此时已过到期 tick；未取消但已过期的仪式返回 ErrCeremonyExpired。
6. 凭据编号已在索引中时返回 ErrCredentialExists，不论它属于哪个租户或哪个账号；该失败不写入任何记录，索引写入与句柄归属同步完成。
7. 挑战只能使用一次：同一仪式成功落库后，再用另一个凭据编号提交返回 ErrChallengeUsed；同一凭据编号重复提交按已登记处理。
8. 用户句柄在全局范围只能归属一个账号，句柄已被其他凭据占用时返回 ErrHandleConflict，本次提交不写入凭据也不消耗挑战。
9. 提交校验全部通过后，凭据索引、用户句柄归属与仪式状态在同一提交点原子写入，任何校验失败都不留下部分记录；落库凭据在查询与快照中都按同一字段集返回。
10. 取消只作用于待提交仪式，取消后状态为已取消且不可恢复；重复取消返回同一条已取消记录且不报错，已登记仪式取消返回 ErrCeremonyState。
11. 查询按凭据编号、用户句柄与用户三个维度返回，UserCredentials 按凭据编号升序，未知返回 false；Exclusions 返回全部已登记凭据编号并按字典序排列，供登记前比对。
12. 快照保存仪式、索引、句柄归属与时钟，恢复失败返回 ErrBadSnapshot 并保留原状态，恢复后已用挑战仍不可再次使用；同一仪式的并发提交只能有一次成功，同一用户句柄的并发登记只能有一次成功。

不要改动上述签名，go test ./... 全部通过即可交付。

## 运行方式

模块路径：`gsb/batch57-go-safety-auth-05`
包名：`task`
实现文件：`passkey_registration_ceremony.go`
测试文件：`tests/test_passkey_registration_ceremony_test.go`

在模块根目录执行：

```
go test ./...
```

只使用标准库，测试不依赖网络、系统时钟或外部服务。
