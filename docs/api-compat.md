# API 兼容策略与生命周期分级

> **口径单源**：三档分级、breaking 定义、`since` 复算公式、嵌套模块边界与 `symbols` `remove` 纪律统一见 [`oekit/matrix-tools/docs/api-lifecycle-guide.md`](https://github.com/oekit/matrix-tools/blob/main/docs/api-lifecycle-guide.md)。
>
> 写给两拨人：**消费方开发者**——升级 pkg 前想知道「哪些包敢随便升、哪些要读
> CHANGELOG」；**改本仓的 AI 代理与维护者**——想改一个包之前先知道「这个
> 级别允许我改什么」。
>
> 本文件是 `api-lifecycle.yaml` 清单的**口径书**：分级的语义在这里定义，
> 清单登记事实，机器门禁保证两边不漂。三者缺一不可——只有文档没有清单，
> 分级半年后漂移；只有清单没有文档，「什么算 breaking」没有裁决依据。
>
> 口径与 `goagent-kernel` 的同名文档同源（同一套分级词表与判定规则），
> 但**各自成册**——两仓的包集合、breaking 纪律与发版节奏都不同，
> 共用一份文档会让两边的裁决依据互相污染。

## 承诺表

机器可读的包级承诺快照（与 `api-lifecycle.yaml` 的 packages 段逐行一致，
`--check-compat-doc` 门禁核对；逐包理由/破坏史看 yaml 的 reason 字段）：

| 包 | 级别 | since | 说明 |
|---|---|---|---|
| `errors` | Stable | v0.86.0 | Stable：同一 minor 线内只 additive |
| `convert` | Stable | v0.61.0 | Stable：同一 minor 线内只 additive |
| `encoding` | Stable | v0.61.0 | Stable：同一 minor 线内只 additive |
| `stringx` | Stable | v0.86.0 | Stable：同一 minor 线内只 additive |
| `slicex` | Stable | v0.86.0 | Stable：同一 minor 线内只 additive |
| `mathx` | Stable | v0.61.0 | Stable：同一 minor 线内只 additive |
| `pathx` | Stable | v0.61.0 | Stable：同一 minor 线内只 additive |
| `jsonrepair` | Stable | v0.61.0 | Stable：同一 minor 线内只 additive |
| `httpjson` | Stable | v0.61.0 | Stable：同一 minor 线内只 additive |
| `procx` | Stable | v0.87.0 | Stable：同一 minor 线内只 additive |
| `shellx` | Stable | v0.61.0 | Stable：同一 minor 线内只 additive |
| `urlguard` | Stable | v0.61.0 | Stable：同一 minor 线内只 additive |
| `cache` | Stable | v0.61.0 | Stable：同一 minor 线内只 additive |
| `pagination` | Stable | v0.87.0 | Stable：同一 minor 线内只 additive |
| `distlock` | Stable | v0.61.0 | Stable：同一 minor 线内只 additive |
| `reflectx` | Stable | v0.61.0 | Stable：同一 minor 线内只 additive |
| `timex` | Stable | v0.61.0 | Stable：同一 minor 线内只 additive |
| `timex/cron` | Stable | v0.61.0 | Stable：同一 minor 线内只 additive |
| `container` | Stable | v0.61.0 | Stable：同一 minor 线内只 additive |
| `contextx` | Stable | v0.61.0 | Stable：同一 minor 线内只 additive |
| `ctxscope` | Stable | v0.61.0 | Stable：同一 minor 线内只 additive |
| `singleflighttest` | Stable | v0.61.0 | Stable：同一 minor 线内只 additive |
| `ptrx` | Stable | v0.61.0 | Stable：同一 minor 线内只 additive |
| `secretx` | Stable | v0.61.0 | Stable：同一 minor 线内只 additive |
| `pii` | Stable | v0.57.0 | Stable：同一 minor 线内只 additive |
| `auditchain` | Stable | v0.61.5 | Stable：同一 minor 线内只 additive |
| `tarx` | Stable | v0.61.5 | Stable：同一 minor 线内只 additive |
| `sse` | Stable | v0.86.0 | Stable：同一 minor 线内只 additive |
| `webhook` | Stable | v0.87.0 | Stable：同一 minor 线内只 additive |
| `bufiox` | Stable | v0.61.5 | Stable：同一 minor 线内只 additive |
| `errors/panictest` | Experimental | v0.71.0 | Experimental：不承诺兼容，升级风险自负（逐包理由看 api-lifecycle.yaml） |
| `subhub` | Experimental | v0.57.0 | Experimental：不承诺兼容，升级风险自负（逐包理由看 api-lifecycle.yaml） |
| `gosafe` | Experimental | v0.64.0 | Experimental：不承诺兼容，升级风险自负（逐包理由看 api-lifecycle.yaml） |
| `canon` | Experimental | v0.61.0 | Experimental：不承诺兼容，升级风险自负（逐包理由看 api-lifecycle.yaml） |
| `bloomx` | Experimental | v0.61.0 | Experimental：不承诺兼容，升级风险自负（逐包理由看 api-lifecycle.yaml） |
| `strmap` | Experimental | v0.61.0 | Experimental：不承诺兼容，升级风险自负（逐包理由看 api-lifecycle.yaml） |
| `enumx` | Experimental | v0.61.0 | Experimental：不承诺兼容，升级风险自负（逐包理由看 api-lifecycle.yaml） |
| `cli` | Experimental | v0.61.0 | Experimental：不承诺兼容，升级风险自负（逐包理由看 api-lifecycle.yaml） |
| `pack` | Experimental | v0.61.0 | Experimental：不承诺兼容，升级风险自负（逐包理由看 api-lifecycle.yaml） |
| `resumable` | Experimental | v0.61.0 | Experimental：不承诺兼容，升级风险自负（逐包理由看 api-lifecycle.yaml） |
| `envx` | Experimental | v0.87.0 | Experimental：不承诺兼容，升级风险自负（逐包理由看 api-lifecycle.yaml） |
| `internal/logkv` | Experimental | v0.61.0 | internal 包，编译期禁止模块外 import，外部不可 import |
| `internal/nilcheck` | Experimental | v0.94.0 | internal 包，编译期禁止模块外 import，外部不可 import |
| `internal/singleflight` | Experimental | v0.61.0 | internal 包，编译期禁止模块外 import，外部不可 import |
| `besteffort` | Experimental | v0.68.0 | Experimental：不承诺兼容，升级风险自负（逐包理由看 api-lifecycle.yaml） |
| `cache/cachetest` | Experimental | v0.61.0 | Experimental：不承诺兼容，升级风险自负（逐包理由看 api-lifecycle.yaml） |
| `timex/clocktest` | Experimental | v0.65.0 | Experimental：不承诺兼容，升级风险自负（逐包理由看 api-lifecycle.yaml） |
| `seqgate` | Experimental | v0.80.0 | Experimental：不承诺兼容，升级风险自负（逐包理由看 api-lifecycle.yaml） |
| `procfs` | Experimental | v0.86.0 | Experimental：不承诺兼容，升级风险自负（逐包理由看 api-lifecycle.yaml） |
| `kv` | Experimental | v0.87.0 | 后端中立 KV 门面（本地/Redis 双后端 + kvtest 契约套件），零生产下游，不承诺兼容 |
| `kv/kvtest` | Experimental | v0.85.0 | kv.Store 契约测试套件（cachetest 同形态），不承诺兼容 |
| `distlock/locallock` | Experimental | v0.84.0 | Experimental：不承诺兼容，升级风险自负（逐包理由看 api-lifecycle.yaml） |
| `redact` | Experimental | v0.95.0 | 凭证脱敏原语（全量打码为 `***REDACTED***`，不保留任何字符），新落地零消费方，不承诺兼容 |

## 为什么要机器可判

本仓发版历史里已有多轮 BREAKING：`cache` 的 Checker 构造期 fail-fast、
`encoding` 五入口分族、`jsonrepair` 的围栏口径单源化、`pagination` 的
WalkEach 形参带 ctx、`urlguard` 的 `WithAllowedSchemes` 改替换语义……
每次都靠单篇 CHANGELOG 承担全部迁移说明——**没有机器可判的机制**，
意味着「文档里写了但代码里没改」没有任何信号。

机制面因此由三件东西组成，各管一段漂移：

| 件 | 管什么漂移 |
|---|---|
| 包注释标记（`// 生命周期: <级别>`） | 分级跟着包走（godoc、代码评审现场都看得见） |
| `api-lifecycle.yaml` 清单 | 全仓一张总表：定级 + 理由 + 定级版本，机器可读 |
| 门禁（判据脚本住治理仓 matrix-tools） | 清单 ↔ 包注释 ↔ 生产包集合，三处一致才绿 |

### 门禁为什么不住在本仓

pkg 是**零第三方依赖仓**（CI 强制 `go list -m all` 只允许本模块一行），
解析 YAML 需要 `gopkg.in/yaml.v3`——门禁若住在本仓就会破这条红线，
而这条红线是本仓「一个 import 即用、零捆绑」承诺的机器形态。

⇒ 判定逻辑放治理仓 `matrix-tools`（Python + pyyaml），本仓只留声明面
（清单 + 包注释标记 + 本文件），**消费方的依赖图不受任何影响**。
这与 `oekit/oekit` 的 BOM 新鲜度门禁是同一范式：「判据脚本住在治理仓，
本仓只有产物」。

## 分级判定规则

**breaking 的定义（四类，命中任何一类即 breaking）：**

1. **改签名**——已有导出函数/方法的参数、返回值、error 类型变化；
   接口新增方法也算（实现方被迫改代码；Stable 接口扩方法的唯一合法形态
   是「新方法 + 零值默认实现」）；
2. **改语义**——签名不变但可观测行为变了：判定结论变化、错误类型变化、
   并发/时序保证变化、输入的合法域变化；
3. **改默认值**——零值语义、缺省配置、缺省超时/阈值变化（调用方一行不改
   却拿到不同行为的，全部算）；
4. **删导出符号**——删除或改名任何导出类型/函数/变量/常量，包括把导出
   符号降级为未导出。

**不是 breaking 的：** 新增导出符号、新增包、修 bug（行为向文档
已声明的语义收敛）、新增错误值（新增错误值不改变既有成功路径）。

## 三档级别

| 级别 | 允许什么 | 承诺什么 |
|---|---|---|
| **Stable** | 同一 minor 线内只允许 additive：新增导出符号、新增方法（且给零值默认实现）、新增错误值 | 同一 minor 线内不得出现上面四类 breaking。跨 minor 需要破坏性变更时 ⇒ 先在本文件与清单里降级为 Experimental 并公告，再改 |
| **Experimental** | 可随时改、删、拆 | **不承诺任何兼容**，升级风险自负 |
| **Deprecated** | 本身仍按 Stable 兼容 | 必须给替代符号与迁移路径；删除只发生在 minor 版本边界，且 CHANGELOG 必须带 BREAKING 段 |

### 定级不靠拍脑袋

每一档定级背后有两把尺：

1. **实测下游消费方计数**——该包在 oekit 矩阵与跨 org 仓里被 import 的
   **消费方仓数 + import 文件数**（两个数都写进清单 reason）。
   消费方为零的包没有「必须兼容」的既成事实，先标 Experimental，
   有下游接手时再转 Stable（这正是「已上架待取货」件的处置口径）。

   ⚠ **计数必须含私有仓**：只列公开仓会把私有消费方整体漏掉——yi-nology/bianque
   是私有仓，匿名列举看不见它，⇒「实测 0 消费」可能是「没扫到」而不是
   「真没有」。换算方法写在 `api-lifecycle.yaml` 头部（候选集 = go.mod 里
   require 了本包的仓 ⇒ 逐仓扫 HEAD 源码的 import），可复算。
2. **历史 breaking 次数与判据成熟度**——判据还在随宿主反馈调整的包，
   标 Stable 就是给自己套一个兑现不了的枷锁。

**注意**：本仓处于 0.x，SemVer 允许 minor 内 breaking——**但那是仓库级的
默认口径，Stable 级是本仓自己加的更严承诺**：Stable 包在 minor 线内不得
breaking，跨 minor 要改就先降级并公告。两者不矛盾——0.x 的宽容度只对
Experimental / Deprecated 生效；Stable 的兑现方式是**先降级**，降级
（Stable → Experimental）本身是允许的合法动作，前提是走完本文件的降级流程
并公告。分级承诺的是「什么时候可以改」，不是「永远不能改」。

## 清单字段口径（api-lifecycle.yaml）

| 字段 | 含义 |
|---|---|
| `pkg` | 包路径（相对仓根；嵌套包用 `/` 分隔） |
| `level` | 三档级别之一；必须与该包 package doc 的 `// 生命周期: <级别>` 标记一致 |
| `since` | **当前级别**的承诺自哪一版起生效（消费者视角：这个包的兼容承诺从哪个版本开始算数）。机制本身落地于 v0.61.0；此前已在承诺中的包按其原定级版本记；新晋升的包记晋升版本 |
| `reason` | 定级理由，每条必填——没有理由的承诺无从复核 |
| `replacement` | 仅 Deprecated 条目可带；形态 `github.com/oekit/pkg/<包>.<符号>`，且该符号必须真实存在（门禁校验） |

## symbol 级退役登记（symbols 段，2026-11-28 起）

包级 `packages` 段给**包**定级；`symbols` 段登记**单个符号的退役**——
源码里出现 `// Deprecated:` 标记，就必须在清单里注册移除计划，否则 CI 判红
（门禁双向判：标记 ↔ 登记缺一即红，selftest 用变异用例钉住）。

| 字段 | 含义 |
|---|---|
| `pkg` + `symbol` | 退役符号所在包与导出符号名（唯一键） |
| `since` | `// Deprecated:` 标记自哪一版起在场（消费者视角：从哪个版本开始该换用法了） |
| `remove` | **承诺删除的最晚版本**（`vX.Y.Z`）：当前最新顶层 tag ≥ `remove` 而符号仍在源码里 ⇒ 门禁判红。到期前删除合法；删除动作本身仍须走 BREAKING + CHANGELOG（见下「移除纪律」）。**必填**——没有期限的退役登记等于无限期兼容承诺 |
| `reason` | 退役理由，每条必填——委托给了谁、语义是否完全一致、还有什么迁移成本 |
| `replacement` | 迁移指向，两形态：`github.com/oekit/pkg/<包>.<符号>`（本仓，门禁验符号存在）或 `stdlib:<小写包>.<导出符号>`（标准库，形态校验） |

**不设 `level`**：`// Deprecated:` 标记本身就是退役信号，两处设 = 两个事实源。

**移除纪律**：`since` 是退役起点，`remove` 是**承诺删除的最晚版本**——不是
「到点自动删」，而是「到点还没删即违约」：

- **到期未删即门禁红**：最新顶层 tag ≥ `remove` 且符号仍在源码里 ⇒ CI 判红。
  退出路径只有一条：**删除符号时同步移除本条登记**（登记指向不存在的符号同样
  判红）；**不允许只改 `remove` 续期**——续期是单方面延期承诺，须按新承诺公告。
- **可以提前删**：在 `remove` 之前删除合法（例如迁移成本已清零）；删除仍只
  发生在 minor 版本边界 + CHANGELOG BREAKING 标注。
- `remove` 必须是 `vX.Y.Z` 形态，且不得早于 `since`（期限早于退役起点是自相
  矛盾的登记）。
- 迁移成本尚未清零（如 v0.70.0 的 `slicex.Chunk` 因迭代器形态差异需调用方
  先迁移）时，用 `remove` 给出**更晚的期限**并在 `reason` 写明为什么，而
  不是留空。`slicex.Chunk` 已于 v0.71.0 移除——改用
  `slices.Chunk`/`slices.Collect`。

## 晋升流程（Experimental → Stable）

1. 清单里该包的 `level` 改 Stable，`since` 记**当前级别生效的版本**，
   `reason` 写明「凭什么」（通常是「已有真实下游接手」，并点名消费方）；
2. 包注释标记同步改（门禁会校验两者一致）；
3. 本文件补一段该包的晋升说明；
4. CHANGELOG 写明晋升版本与影响面。

**晋升门槛**（与「定级不靠拍脑袋」的两把尺同源，缺一不可）：

- 有**真实下游消费方**——实测 import 计数 ≥ 1，且是**生产代码**消费
  （只在 `_test.go` 里出现不算宿主接入）；
- 判据面**已定型**——清单 reason 里不再有「还会随…调整 / 增补」这类自述。

## 降级流程（Stable → Experimental）

1. 清单里该包的 `level` 改 Experimental，`reason` 写明「为什么现在不能
   继续承诺」；
2. 包注释标记同步改（门禁会校验两者一致）；
3. 本文件补一段该包的降级说明；
4. CHANGELOG 写明降级版本与影响面。

**降级不是甩锅**——降级后仍要尽量给消费方留迁移窗口；只有在判据本身
正在重构、任何中间态都会误导调用方时，才允许直接改行为并公告。

## 已发生的级别变更（留痕）

| 版本 | 包 | 变更 | 依据 |
|---|---|---|---|
| v0.61.0 | 全部 42 个生产包 | 首次定级（机制落地） | 逐包核「实测下游消费方 + 历史 breaking 次数」两把尺 |
| v0.61.5 | auditchain | Experimental → Stable | 下游 yi-nology/bianque 已切本包并合入（bianque#6） |
| v0.61.5 | tarx | Experimental → Stable | 下游 yi-nology/jumpserver-exec 与 yi-nology/git-ferry-core 已切本包并合入（jumpserver-exec#34） |
| v0.61.5 | sse | Experimental → Stable | oekit/hertz 的 SSE 端点已复用本包——实测消费方，原记「0 消费」有误 |
| v0.61.5 | webhook | Experimental → Stable | yi-nology/go-git-platform 与 yi-nology/gopkg 已消费本包——实测消费方，原记「0 消费」有误 |
| v0.61.5 | bufiox | Experimental → Stable | yi-nology/go-git-platform 已消费本包——实测消费方，原记「0 消费」有误 |

## 新增包的定级纪律

新增生产包 ⇒ 清单同步登记 + 包注释打标记。定级默认从 **Experimental**
起步：有真实下游消费方、且判据面经至少一次宿主接入验证后，再申请转 Stable。
理由是「新包的 API 形状通常在第一次真实接入后才会收敛」——先承诺再违约，
比先不承诺更伤消费方。

## 怎么查一个包现在什么级别

```bash
# 清单里的定级与理由
grep -A3 'pkg: <包名>' api-lifecycle.yaml

# 包注释里的标记（godoc 里也看得见）
grep -rn '生命周期[:：]' <包名>/
```
