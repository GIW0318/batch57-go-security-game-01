# 同类型替换核对表

模块：`gsb/batch57-go-safety-auth-06` / `mfa_enrollment_ceremony.go`（包 `task`）
逻辑时钟：所有"当前时刻"均指 `SetNow` 注入的逻辑时刻；到期判定为 `now >= ExpiresAt`（含等于）。
配置约定：`MaxPendingPerUser=3`、`MaxActiveFactors=4`、`MaxVerifyAttempts=3`（与 tests 一致）；上限取非正值时对应检查关闭。

## 一、激活与旧因子退役同迁移

| # | 触发输入 | 期望结果 | 期望错误码 |
|---|----------|----------|------------|
| 1.1 | u1 已有 active 的 totp 因子 F1；新登记单 E2（u1/totp）验证通过后 `Activate(E2.ID)` | 同一迁移内：F1 置 `retired`、`RetireReason="replaced"`、`RetiredAt=now`；新因子 F2 写入活跃集合；E2 置 `active`；`ActiveFactors("u1")` 只剩 F2；`ActivationResult.RetiredFactorIDs=[F1.ID]`；类型纪元 +1 | 无（成功） |
| 1.2 | 同类型无活跃因子时 `Activate`（首次登记） | 只写入新因子，`RetiredFactorIDs` 为空，类型纪元 +1 | 无（成功） |
| 1.3 | 激活后该用户活跃因子总数（现有活跃 − 同类型退役 + 新因子）> `MaxActiveFactors` | 不发生任何迁移：旧因子保持 active，登记单保持 `verified`，类型纪元不变 | `ErrFactorLimit` |
| 1.4 | 对非 `verified` 登记单（pending / active / expired / rejected / cancelled）调用 `Activate` | 状态不变，无迁移 | `ErrEnrollmentState` |
| 1.5 | `Activate("enr-missing")` 未知登记单 | — | `ErrEnrollmentNotFound` |
| 1.6 | 两个 goroutine 并发 `Activate` 同用户同类型的两张 verified 登记单 | 互斥串行：恰好 1 个成功（完成 1.1 的迁移），另 1 个登记单置 `rejected`；活跃集合只剩 1 个因子 | 败者 `ErrTypeConflict` |

## 二、类型纪元冲突

| # | 触发输入 | 期望结果 | 期望错误码 |
|---|----------|----------|------------|
| 2.1 | E2、E3 先后验证通过（记录验证时纪元 N）；`Activate(E2)` 推进纪元到 N+1 后 `Activate(E3)` | E3 置 `rejected`，活跃集合不变 | `ErrTypeConflict` |
| 2.2 | 验证成功时 | 只置 `verified`，记录 `VerifiedAt` 与当前类型纪元 `VerifiedEpoch`，活跃因子集合不变 | 无（成功） |
| 2.3 | `RetireFactor(F1, "lost-device")` 退役 active 因子 | F1 置 `retired`、记录原因与时刻；**类型纪元不变**（只有激活推进纪元） | 无（成功） |
| 2.4 | `RetireFactor` 对已退役因子、或原因为空 | 状态不变 | `ErrFactorState` |
| 2.5 | `RetireFactor("fac-missing", ...)` 未知因子 | — | `ErrFactorNotFound` |
| 2.6 | 快照恢复后对恢复前已 `verified` 的登记单 `Activate` | 纪元随快照恢复，激活照常成功并退役旧因子；恢复过程本身不激活任何登记单 | 无（成功） |

## 三、待决上限与验证次数

| # | 触发输入 | 期望结果 | 期望错误码 |
|---|----------|----------|------------|
| 3.1 | 用户已有 3 张 pending+verified 登记单，再 `StartEnrollment` | 不新建、不挤掉已有登记单 | `ErrPendingLimit` |
| 3.2 | 取消其中一张后再 `StartEnrollment`；或换一用户发起 | 正常新建 pending 登记单 | 无（成功） |
| 3.3 | `StartEnrollment` 用户/类型/绑定信息/口令任一为空，或 `ExpiresAt <= now` | 不新建 | `ErrInvalidEnrollment` |
| 3.4 | 口令错误第 1、2 次（未达 `MaxVerifyAttempts`） | `Attempts` 累加，登记单保持 `pending` | `ErrVerificationFailed` |
| 3.5 | 口令错误第 3 次（达到 `MaxVerifyAttempts`） | 登记单置 `rejected`，`Attempts=3` | `ErrVerifyLimit` |
| 3.6 | 口令正确 | 置 `verified`，`Attempts` 不再增加 | 无（成功） |
| 3.7 | 对终态登记单（expired/rejected/cancelled/active）重复提交验证 | 不消耗验证次数，状态不变 | `ErrEnrollmentState` |

## 四、到期清扫

| # | 触发输入 | 期望结果 | 期望错误码 |
|---|----------|----------|------------|
| 4.1 | pending/verified 登记单在 `now >= ExpiresAt` 后提交验证 | 登记单置 `expired` | `ErrEnrollmentExpired` |
| 4.2 | 已 expired 登记单再次提交验证 | 保持 `expired`，不消耗次数 | `ErrEnrollmentState` |
| 4.3 | 到期后重新发起同类型登记 | 得到全新登记单 ID，旧 expired 单不被覆盖 | 无（成功） |
| 4.4 | `SweepExpired()`，存在多张过期 pending/verified | 全部置 `expired`，按到期时刻升序返回（同刻按登记顺序）；未到期与 cancelled/rejected/active 登记单保持原状 | 返回过期登记单列表 |
| 4.5 | 再次 `SweepExpired()` | 已清扫的不重复出现 | 返回空列表 |

## 五、快照与查询

| # | 触发输入 | 期望结果 | 期望错误码 |
|---|----------|----------|------------|
| 5.1 | `Snapshot()` 字节数 > `MaxSnapshotBytes`（>0 时） | 不产出快照 | `ErrSnapshotLimit` |
| 5.2 | `Restore("{not-json")` 等非法字节 | 状态不变 | `ErrBadSnapshot` |
| 5.3 | `ActiveFactors(u)` | 只含 u 的 active 因子，先按因子类型再按激活顺序 | — |
| 5.4 | `ExportFactors(u)` | 含 u 的已退役因子，按激活顺序 | — |
