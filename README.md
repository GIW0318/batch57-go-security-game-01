# batch57-go-game-dev-25 / mail_attachment_warden

模块路径：`gsb/batch57-go-game-dev-25`
包名：`task`
实现文件：`mail_attachment_warden.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-25` 导入实现）

## 题面

游戏内邮件到期后仍能被领取，背包只剩一格时两件附件被取走了其中一件，同一件附件在重复点击下被结算两次，到期邮件该退回的附件也没有生成退回记录。请在模块 gsb/batch57-go-game-dev-25 的文件 mail_attachment_warden.go 中实现包名 task、核心类型 MailAttachmentWarden 的邮件附件领取与到期退回。

公开接口如下：
NewMailAttachmentWarden(cfg MailConfig) *MailAttachmentWarden
Config() MailConfig
SetTick(tick uint64) error
Tick() uint64
DeliverMail(mailID, source string, attachments []AttachmentSpec, expireTick uint64) (MailRecord, error)
ClaimOne(mailID string, seq int) (ClaimResult, error)
ClaimAll(mailID string) (ClaimResult, error)
ExpireScan() []string
ReturnOnExpire(mailID string) (ClaimResult, error)
MailStateOf(mailID string) (MailRecord, bool)
AttachmentStateOf(mailID string, seq int) (Attachment, bool)
ReturnRecords(source string) []ReturnRecord
BackpackUsed() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 邮件标识与来源去除空白后不得为空，分别返回 ErrInvalidMail 与 ErrInvalidSource；附件至少一件，每件的物品标识非空、数量与占用空位为正，不合规返回 ErrInvalidAttachment；附件序号从 1 连续分配，同一封邮件内的物品标识可以重复但序号必须唯一；重复邮件返回 ErrMailExists，邮件数达到上限返回 ErrMailLimit，附件数达到上限返回 ErrAttachmentLimit。
2. 到期 tick 必须大于当前 tick，否则返回 ErrInvalidExpire；SetTick 只接受不倒退的 tick，倒退返回 ErrTickRegression；模块不读系统时钟。
3. 单件领取先做背包空位检查：空位不足返回 ErrBackpackFull 且附件保持 pending、背包占用不变；成功则附件转 claimed，背包占用增加该件空位数。
4. 一键领取先把所有 pending 附件的空位总量与背包余量比较，任一件放不下就全部不取、全部保持 pending；放得下才按序号逐件转 claimed。
5. 同一附件只能领取一次：已领取再领返回 ErrAlreadyClaimed，已退回再领返回 ErrAlreadyReturned；单件与一键领取共用这条规则。
6. 当前 tick 达到或超过到期 tick 后，任何领取都返回 ErrMailExpired，不依赖是否已经扫描过；到期判定只认逻辑 tick。
7. ExpireScan 只处理达到到期 tick 且仍有 pending 附件的邮件：把这些附件转 returned，按来源写入逐件退回记录，邮件状态转 returned；全部已领取的邮件不转退回。退回记录逐件一条，包含来源、邮件标识、物品标识、数量、空位数与附件序号。
8. 退回不占用背包空位，已领取的附件在到期后保持 claimed，不重复计入背包；ExpireScan 可以重复调用，第二次不再产生新的退回记录。
9. ReturnOnExpire 在到期 tick 之前返回 ErrMailNotExpired；到期后与扫描等价，重复调用幂等并返回同一批已退回序号；没有 pending 且全部已领取时返回 ErrAlreadyClaimed。
10. ReturnRecords 按来源过滤，并按邮件标识、附件序号升序返回；MailStateOf、AttachmentStateOf 与 BackpackUsed 反映当前状态；领取或查询时邮件不存在返回 ErrMailNotFound，附件序号不存在返回 ErrAttachmentNotFound。
11. 快照覆盖 tick、邮件、附件状态、背包占用与退回记录；恢复后 MailStateOf、AttachmentStateOf、BackpackUsed 与快照前一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：领取与背包占用必须在同一提交内完成，并发领取同一附件只允许一次成功；附件状态只能从 pending 转 claimed 或 returned，进入终态后不可逆；邮件数、单邮件附件数、背包空位与一次批量领取的空位总量分别判定，超限不产生部分结果。

交付时给出同一封两件附件的邮件在背包余量 1、2、3 三种情况下的领取结果，以及到期后逐件退回记录；每组数字必须与 ClaimAll 的返回和 ReturnRecords 的内容逐项对得上，任何一件的背包占用与退回序号都不能错位。

## 运行方式

在题包根目录执行：

```bash
go test ./...
```
