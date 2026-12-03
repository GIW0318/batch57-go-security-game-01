# batch57-go-safety-other-04

## 题面

审计查询接口返回的记录里带出了脱敏字段的原值，同一主体对同一对象的连续读取在记录上散成十几条，脱敏规则换代后旧记录又被按新版本解释，审计侧无法判断某次读取当时用的是哪套规则。请重做脱敏读取记账模块，路径 gsb/batch57-go-safety-other-04，文件 masking_read_audit.go，包名 task，核心类型 MaskingReadAudit，只用标准库。

公开接口如下：
- NewMaskingReadAudit(cfg MaskingConfig) *MaskingReadAudit
- (a *MaskingReadAudit) Config() MaskingConfig
- (a *MaskingReadAudit) InstallRules(version int, rules []RuleSpec) error
- (a *MaskingReadAudit) ActiveVersion() int
- (a *MaskingReadAudit) ResolvePath(version int, path string) (RuleSpec, bool)
- (a *MaskingReadAudit) AdvanceTo(tick int) error
- (a *MaskingReadAudit) Tick() int
- (a *MaskingReadAudit) SubmitRead(req ReadRequest) ([]AuditEntry, error)
- (a *MaskingReadAudit) SealCurrent() (int, error)
- (a *MaskingReadAudit) Entries(subject, object string) []AuditEntry
- (a *MaskingReadAudit) Entry(entryID string) (AuditEntry, bool)
- (a *MaskingReadAudit) EntriesByVersion(version int) []AuditEntry
- (a *MaskingReadAudit) Snapshot() ([]byte, error)
- (a *MaskingReadAudit) Restore(data []byte) error

行为与边界：
1. 规则按版本安装，版本号必须严格大于当前版本，重复或更小的版本返回 ErrRuleVersionConflict；单条规则路径为空、含空白字符或同一版本内重复时返回 ErrInvalidRule，失败时不得改动已生效版本。
2. 字段路径支持精确匹配与点分前缀匹配，前缀只在分隔符处成立，user.email 不匹配 user.email_verified；同一字段命中同一版本内多条规则时取路径最长的一条，长度相同取路径字典序靠前者。
3. 读取请求必须带读取标识、主体、对象和非空路径列表，任一为空返回 ErrInvalidRead；未安装任何规则时提交返回 ErrRuleNotFound；同一请求内重复出现的路径只计一次。
4. 只有命中脱敏规则的字段才生成审计条目，未命中的字段既不记账也不出现在返回值里；条目只保存字段路径、规则版本、规则标记与计数，任何路径都不得写入字段原值；条目编号在一份快照内唯一且单调，不随窗口推进重排。
5. 同一读取标识重复提交按幂等处理：返回首次生成的条目，计数不变，也不产生第二条记录，即使两次提交之间已经跨过记账窗口或窗口已封条。
6. 合并键为主体、对象、解析后的字段路径与窗口编号；键相同的读取在同一窗口内合并为一条并累加计数，不同字段即使主体与对象相同也必须各自成条。
7. 单条计数达到配置上限后继续到来的读取不再累加，只把条目标记为已截断；计数恰好到达上限本身不算截断。
8. 记账窗口按 tick 除以窗口长度取整划分，AdvanceTo 只能前进，回退返回 ErrTickRegression；进入新窗口时不复制旧窗口条目，旧窗口条目一律置为封条态。
9. SealCurrent 封印当前窗口并返回其编号，已封条窗口内的新读取返回 ErrWindowSealed；封条条目仍参与查询，但不得再被合并或改写。
10. 规则换代只影响之后的读取，已生成的条目保留原版本编号，EntriesByVersion 仍按旧版本归集，不得按新规则重新标注。
11. Entries 按窗口升序、条目编号升序返回，Entry 查不到返回 false；窗口长度与计数上限小于 1 时按 1 处理。
12. 提交读取、封条与换版在同一临界区内完成，同一读取标识的并发提交只能产生一条记录且计数只加一次；快照保存规则版本、条目计数、窗口编号与封条状态，恢复失败返回 ErrBadSnapshot 并保留原状态。

公开签名保持原样，实现以 go test ./... 全部通过为完成标准。

## 运行方式

模块路径：`gsb/batch57-go-safety-other-04`
包名：`task`
实现文件：`masking_read_audit.go`
测试文件：`tests/test_masking_read_audit_test.go`

在模块根目录执行：

```
go test ./...
```

只使用标准库，测试不依赖网络、系统时钟或外部服务。
