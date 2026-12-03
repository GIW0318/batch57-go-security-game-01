# batch57-go-safety-auth-13 / scim_patch_evaluator

模块路径：`gsb/batch57-go-safety-auth-13`
包名：`task`
实现文件：`scim_patch_evaluator.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-13` 导入实现）

## 题面

身份目录的批量改写请求返回成功，资源却只改了一部分字段：第三个操作失败时前两个已经生效；两份基于同一版本的请求先后提交，后写覆盖先写；删除一个不存在的数组元素还把整份请求判成失败。请在模块 gsb/batch57-go-safety-auth-13 的文件 scim_patch_evaluator.go 里实现包名 task、类型 ScimPatchEvaluator 的补丁求值器，只用标准库，资源全部在内存中维护。

关键方法签名：
NewScimPatchEvaluator(cfg EvaluatorConfig) *ScimPatchEvaluator
Config() EvaluatorConfig
CreateResource(resourceID, displayName string) (Resource, error)
ResourceOf(resourceID string) (Resource, bool)
SetImmutableAttributes(paths []string) error
ImmutableAttributes() []string
VersionOf(resourceID string) (int, bool)
PreviewPatch(request PatchRequest) (PatchPreview, error)
SubmitPatch(request PatchRequest) (PatchResult, error)
DiscardPreview(previewID string) error
ResultByIdempotencyKey(key string) (PatchResult, bool)
Audit() []EvaluatorAuditEvent
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 资源标识与显示名非空且唯一，新资源版本为 1、Active 为 true；重复返回 ErrResourceExists，空值返回 ErrInvalidResource，资源数超过 MaxResources 返回 ErrResourceLimit。
2. 路径只支持 displayName、externalId、nickName、active 四个标量，以及 emails[type eq "work"].value 与 emails[type eq "home"].value 两个过滤路径；其他路径返回 ErrUnknownPath；路径段数超过 MaxPathDepth 返回 ErrPathTooDeep。
3. 操作只有 add、replace、remove，其他返回 ErrInvalidOperation；active 的取值只接受 true 与 false，否则返回 ErrInvalidOperation；一次请求 0 个操作返回 ErrInvalidRequest，超过 MaxOperations 返回 ErrOperationLimit，整份不执行。
4. 预检把全部操作依次应用到资源副本，记录每条操作的 applied 或 noop；任一操作非法整份返回对应错误且当前资源不变；预检不改变资源版本，预检数量超过 MaxPreviews 返回 ErrPreviewLimit。
5. 提交先看幂等键：同一键与同一请求再次提交返回首次结果并把 Replayed 置为真，不再推进版本，也不再校验版本前置；同一键配不同请求返回 ErrIdempotencyConflict；键为空返回 ErrInvalidRequest。
6. 版本前置：请求基准版本必须等于当前版本，否则返回 ErrVersionConflict；提交成功后版本只前进一次，与操作条数无关；整份补丁都是 noop 时版本保持不变。
7. 原子性：预检与提交都在副本上完成，全部操作合法才替换当前资源；任一操作指向未知路径、不可变属性或非法取值时整份拒绝，已试算成功的字段也不落地。
8. 不可变属性集合由 SetImmutableAttributes 整体替换，只接受四个标量根路径，其他路径返回 ErrUnknownPath；任何操作碰到不可变属性返回 ErrImmutableAttribute，整份拒绝；合法修改与不可变修改混在同一份补丁时合法部分也不落地。
9. noop 归类：标量写成与当前相同的值、删除已经不存在的数组元素、清空已经为空的标量都算 noop，不报错；删除缺失的过滤成员同样算 noop，不推进版本。
10. 过滤路径规则：add 在成员不存在时追加、存在时覆盖其值；replace 要求成员存在，否则返回 ErrPathNotFound；remove 删除已有成员。
11. 同一资源上两个携带相同基准版本的提交只能有一个成功，另一个返回 ErrVersionConflict，最终资源只包含胜者的修改；并发提交不得出现半份补丁。
12. 快照覆盖资源、不可变集合、预检、幂等结果与审计事件，恢复后版本与结果一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变；预检、提交、丢弃与拒绝都写入带递增序号的审计事件。

硬约束：版本前置与原子替换同时成立，提交失败不留半份修改；同一幂等键只产生一个结果，重复提交按首次结果返回；操作条数、路径深度、预检数量与资源数量都有上限，超限整次拒绝。

交付时给出同一请求在预检、提交、重放、键冲突四种路径下的版本与操作归类，并列出被整份拒绝时保持原值的字段。

## 运行方式

```bash
go test ./...
```
