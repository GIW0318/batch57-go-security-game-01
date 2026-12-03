# batch57-go-safety-vuln-07 / waf_phase_evaluator

模块路径：`gsb/batch57-go-safety-vuln-07`
包名：`task`
实现文件：`waf_phase_evaluator.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-vuln-07` 导入实现）

## 题面

一条放行规则出现在请求头阶段的第一位，请求体阶段的阻断规则被一起跳过，攻击载荷因此放行；同一条请求的异常评分已经达到阈值，却又被后面的阻断规则重复裁决了一次。边缘防护的规则引擎把放行与阻断混在同一个阶段结果里，审计记录也无法说明哪条规则先命中。请在模块 `gsb/batch57-go-safety-vuln-07` 的文件 `waf_phase_evaluator.go` 里实现包名 `task`、核心类型 `WafPhaseEvaluator` 的请求阶段规则求值器。

关键方法签名：
NewWafPhaseEvaluator(cfg WafConfig) *WafPhaseEvaluator
Config() WafConfig
Generation() int
RegisterRule(rule WafRule) (WafRule, error)
RuleStateOf(ruleID string) (WafRule, bool)
Rules() []WafRule
ReplaceRuleSet(rules []WafRule) (int, error)
Evaluate(req WafRequest) (WafVerdict, error)
VerdictOf(requestID string) (WafVerdict, bool)
Trace(requestID string) ([]TraceEntry, bool)
SkippedRules(requestID string) []SkippedRule
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 规则标识去空白后非空且唯一，阶段必须是配置声明的阶段之一，优先级不小于零，动作只能是阻断、放行、评分；评分动作的分值必须为正，非评分动作的分值必须为零。违规返回 ErrInvalidRule 或 ErrInvalidPhase，重复返回 ErrRuleExists，规则数达到上限返回 ErrRuleLimit。
2. 阶段按配置顺序求值；同一阶段内按优先级从小到大，同优先级按登记顺序。
3. 阻断规则命中立即终止整条求值，后续阶段和同阶段剩余规则全部记为跳过，原因 blocked，裁决为阻断并记录命中规则与阶段。
4. 放行规则命中只把同阶段剩余规则记为跳过，原因 allow，然后继续下一阶段；它不能终止其它阶段。
5. 评分规则命中累加到请求评分，不单独改变裁决；到达阶段末尾时，评分达到阈值才把裁决改为阻断并记录 ScoreBlocked。
6. 评分恰好等于阈值与同阶段阻断命中同时出现时，阻断规则优先，评分不再决定裁决。
7. 同一阶段里放行规则排在阻断规则之前时，该阻断规则被跳过、不产生阻断，只有后续阶段的规则继续求值。
8. 请求标识非空且只求值一次；重复返回 ErrRequestExists，请求数达到上限返回 ErrRequestLimit，未知请求的裁决、求值记录与跳过查询返回空或 false。
9. 每次求值在开始时钉住当时的规则集代际与规则副本；求值过程中替换规则集不影响本次结果，替换之后的新请求使用新代际。
10. 求值记录按求值顺序记载每条规则的标识、阶段、优先级、动作、是否命中、是否跳过、原因与本次评分；未命中的规则也要留痕，供审计核对。
11. 规则集替换要么整体生效要么完全不生效：任一条规则非法或标识重复即返回错误，当前代际与规则保持不变。
12. 快照保存配置、代际、规则与全部请求的裁决和求值记录；恢复后查询结果一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：确定性，同一代际与同一请求只产生一份求值记录；阶段顺序与规则优先级共同构成求值策略，同一输入只能得到一种裁决；并发求值同一请求只允许一次成功；快照恢复要能按阶段重放求值记录。错误码除上面列出的以外不再增加。交付时给出两次求值的完整记录，标出每条规则被跳过时的原因，并确认阻断规则所在阶段。

## 运行方式

```bash
go test ./...
```
