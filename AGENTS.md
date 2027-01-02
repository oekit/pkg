# AGENTS.md — oekit/pkg

> 微工具集 44 合 1（errors/bloomx/besteffort/contextx/ctxscope/container/distlock/stringx/slicex/enumx/convert/encoding/gosafe/jsonrepair/httpjson/mathx/pathx/pagination/ptrx/reflectx/secretx/shellx/timex/cache/bufiox/strmap/singleflighttest/urlguard/webhook/cli/pack/procx/tarx/resumable/auditchain/canon/sse/pii/subhub/envx/seqgate/procfs/kv/redact；v0.83.0 起新增 procfs 子包——/proc 读取/解析原语（PSI pressure、进程 stat/status，缺失/缺行显式报错不伪装零值，Linux 专用读取面 _linux.go 隔离、非 Linux 返回 ErrUnsupported，pkg#795）；v0.80.0 起新增 seqgate 子包——按键单调序号闸 + 在途精确回滚（收编自 yi-nology/goagent-kernel#664 的 checkpoint.SeqGate：机制单源上提，收编只做「编排键 RunID → 键」「快照 → (键, 序号)」的泛化；⚠️ 判定语义**已按 kernel#724（P0）修正**——已落库地板与在途集分作两格（committed/inflight）并新增 Commit 出口，既有用例整体随迁且**地板语义逐条对齐**）；v0.76.0 起新增 envx 子包——K=V 环境变量清单纪律单源（逐条 K=V 形态校验/键冲突即拒不静默覆盖/确定性排序/错误文案只报键与序号不携值，pkg#722 收编件）；v0.68.0 起新增 besteffort 子包——弃子限时执行原语 Do：到点返回真实超时、fn 后台继续至自然完成（redisx#296 黑洞基准裁决收编）；v0.10.0 起 uidgen/validator 拆至独立仓（2026-11-23 改名 authx，2027-01-01 改回 kitx）；v0.57.0 起 pii/subhub 自 goagent-kernel 上移、toolname 上移后于 v0.59.0 删除归位 oagentkit）；distlock（v0.45.0 起，etcdx#123 治本侧）后端中立分布式锁契约单源——Locker 接口 + ErrLockNotAcquired/ErrLockTimeout/ErrLockNotHeld 哨兵 + WithLock 骨架，零依赖（连 oekit 内部也不依赖），redisx/etcdx 的 distlock 改为消费本包（同进程同一 interface 类型，errors.Is 跨后端正确分类）；reflectx（v0.46.0 起，core#130 治本）反射共享原语单源——DeepCopyValue 深拷贝（reflect.Value 递归 + 指针环防护：按指针身份记忆、先注册再下探、环内结构共享关系原样保留），core/config 与 pkg/pagination 两侧平行实现收敛于此；errors（v0.12.0 起）New/As/Is/Unwrap 与 stdlib 同型透传——下游哨兵/As 判定单 import 即可，类型同一性红线可完整执行；cache（v0.4.0 起）含缓存接口 CacheAside + BatchGetter 批量能力（MGet）+ LocalCache/SingleFlightCache + cachetest 契约（Run 真实时间 + RunWithClock 假时钟确定性 TTL 边界）+ Checker；LocalCache 时钟可注入（LocalConfig.Now——TTL/NullTTL 全路径确定性测试，v0.13.0 起）；v0.16.0 起 LocalCache 可选形状——NoBackgroundSweep 关闭后台清扫 goroutine（嵌入式/短命进程，公开 Sweep 手动清扫口）、CloneOnRead 读命中返回副本（调用方可改写不污染缓存）、EvictPolicy 可选 LRU（默认 FIFO 不变）、GetEx 区分未命中与值为 nil（新增能力以可选接口 Sweeper/HitGetter 外置，不破坏其它后端）；v0.23.0 起补 Peek 非删除式读（可选接口 PeekGetter 外置——读到过期条目只算不命中、不删除它，stale-if-error 兜底需要那份过期真值留在表内；SingleFlightCache 包装 LocalCache 时曾因前置检查走 Get 惰性删除而静默废掉 StaleIfError，#72）；container（v0.9.0 起，收编原 collectionx）泛型容器 Set/Ring/Queue/SafeMap + Map（sync.Map 背书）/Slice（并发安全）；mathx/jsonrepair（v0.11.0）Unstable 单边向上抖动 Upward / 宽松解析 UnmarshalLenient / 抽对象与抽数组对称原语 ExtractObject·ExtractArray（v0.18.0 起——多段数组与散文含 '{' 的数组文本不再整段作废，取首个口径与对象面一致）；timex/stringx（v0.7.0 起）时间段边界 BeginningOf/EndOf 七对（分/时/日/周/月/季/年，周起始显式参数）+ trie 多模式替换器 Replacer（最长匹配）/ NewMask 敏感词遮罩；stringx Masker（v0.16.0 起）正则脱敏——按形态分类打码（形态标签进掩码供审计读）+ 保留首尾各 ≤4 字符定位线索且不可复原（保留位封顶不随长度变化），规则表由调用方完全提供；singleflighttest（v0.8.0 起）singleflight 共享契约测试套件（internal 与 concurrency 双侧引用）；urlguard（v0.15.0 起）出站 SSRF 防护原语——CheckURL 字面量校验（私网/loopback/链路本地含云元数据 169.254.169.254/CGNAT/ULA/组播保留、.internal·.local·localhost 域名、scheme 白名单、IPv4-mapped IPv6 归一）+ DialFunc 拨号层预解析校验与实际 RemoteAddr 端点核对闭合 TOCTOU（Happy-Eyeballs 覆盖），构造态豁免 WithAllowPrivate/WithAllowCIDRs/WithAllowDomains，与 httpx WithDialFunc 一行组合（httpx#11）；cli（v0.16.0 起）框架无关可单测的子命令分发原语——App/Command + 退出码 0/1/2 写死在包里、usage 按 Summary 自动生成、不读 os.Args 不调 os.Exit（输出流全由调用方给）；pack（v0.16.0 起）迁移包容器原语——zip + manifest（格式版本/条数/每文件 SHA-256）+ JSONL 流式读写 + Inspect 体检一次列全问题并区分包损坏与版本不认识；tarx（v0.42.0 起）目录 tar 传输三件套（同口径预扫 Scan/流式写出 Write/防御式解包 Extract 跳过并点名 Zip Slip 穿越条目 + sha256 manifest 自证，#326；同波引入的 config 配置管线已随「配置双轨」治理删除——规范实现在 oekit/core/config）；v0.43.0 起三处收口——cache.Checker 构造期 fail-fast（nil refresh panic/WithClock(nil) 回退默认，#356）+ 刷新跑在 WithoutCancel 上（leader 断开不再把取消缓存成 failTTL 传染等待者，瞬态 Canceled 不入缓存，#352）+ SingleFlightCache 按调用注入路径不再按 key 合并（source 不可比较，合并即串味/丢 TTL/强刷退化；Refresh 与 load 分键，#353）；container.Ring 逻辑序归基（32 位平台高频写入不再回绕出负下标 panic，#354）；cache/pack/urlguard 三个裸 Option 改名 CheckerOption/WriterOption/GuardOption（#355，禁裸 Option 仓规收尾）；v0.44.0 起三面补齐——shellx 词法事实面 Analyze（tokenize：普通词/重定向运算符+目标/动态词三类事实分离 + HasRedirect/HasDynamic/按控制符分段，前缀规则判据不再被「git status > /etc/passwd」整类绕过，判不了就报错不尽力解析，#358）+ procx 子进程内存上限原语（WithMemoryLimit/MemGroup：cgroup v2 memory.max 创建·设置·清理 + MemoryLimitCapable 问询面，兑现失败 fail closed 拒绝执行不静默不限、OOM-kill 与非零退出可辨、换出面一并封死、非 Linux 如实降级，#359）+ resumable 分片上传/断点续传会话面（新包：会话创建/分片登记/断点查询/完成/中止/Sweep 状态机，CAS 进度·合并抢占·双源对账·孤儿清扫四坑单点化，纯内存状态面 + ChunkStore 接口化存储后端，#361）；v0.49.0/v0.50.0 起三件下沉新包——auditchain（append-only 审计哈希链内核：canonical 字段序单源 + sha256 链 + verify 首断点即停，宿主注入行源）、sse（游标回放应答器：订阅先于回放去重 + 心跳注释帧 + 慢消费者断流自愈；v0.77.0 起补客户端侧对偶——帧解析 ParseFrame/FrameReader + 消费游标去重判据 ClientCursor/AheadOf，消费侧去重状态塌缩成一个整数、内存有界 O(1)，pkg#751）、canon（策略面规范形指纹：canonical→版本哈希 + facet diff，schema 升格兜底）；v0.85.0 起新增 kv 子包——后端中立 KV 契约 + LocalStore（内存 LRU 实现）+ kvtest 契约套件（自 redisx/kv 迁入中立面，pkg#806）；redact 子包——请求体/日志字段敏感信息脱敏原语（凭证全量打码 ***REDACTED*** 不保留前后缀，与 stringx.Masker/pii 的定位口径分开，pkg#989/#990）
> 当前版本：`v0.95.1` · module：`github.com/oekit/pkg` · org：[oekit = Open Easy Kit](https://oekit.github.io)

## 本仓包含
`auditchain/`、`besteffort/`、`bloomx/`、`bufiox/`、`cache/`、`cache/cachetest/`、`canon/`、`cli/`、`container/`、`contextx/`、`convert/`、`ctxscope/`、`distlock/`、`encoding/`、`envx/`、`enumx/`、`errors/`、`errors/panictest/`、`gosafe/`、`httpjson/`、`internal/logkv/`、`internal/singleflight/`、`jsonrepair/`、`mathx/`、`pack/`、`pagination/`、`pathx/`、`pii/`、`ptrx/`、`procx/`、`procfs/`、`reflectx/`、`resumable/`、`secretx/`、`shellx/`、`singleflighttest/`、`slicex/`、`seqgate/`、`sse/`、`stringx/`、`strmap/`、`subhub/`、`tarx/`、`timex/`、`timex/clocktest/`、`timex/cron/`、`urlguard/`、`webhook/`

## 硬规则速览（全矩阵适用）

### 分层与依赖
- 依赖严格自底向上，禁止反向依赖；本仓的矩阵内依赖见 README「矩阵总览」表
- 微工具集统一在 `github.com/oekit/pkg`；本仓新增基础工具前先确认 pkg 里没有
- `pkg` 是**零第三方依赖仓**（go.mod 零 require，仅标准库，CI 强制）——需要三方能力的基础工具拆独立仓（先例：kitx）

### 错误处理
- 业务错误（需 BizCode/HTTPCode 双轨、可被 As/Is 判定）统一用
  `github.com/oekit/pkg/errors` 的 BizError（命名工厂 NewNotFoundError 等）
- 普通错误包装允许 stdlib：`fmt.Errorf("...: %w", err)` / `errors.New`
- BizError 载体同一进程只此一套：混入其他 BizError 实现会打断 As/Is 判定（Not Found 变 500）
- handler 层统一 `mw.Fail(ctx, c, err)` 出口；所有 error 禁止 `_` 忽略

### 日志
- 门面 `github.com/oekit/logx`：业务服务 `logx.WithService("svc")`；
  **SDK/基础包必须 `logx.Delegating("组件名")` 懒解析**（禁止 Default()/WithService 声明包级 logger）
- kv 结构化风格为默认；`Ctx*` 方法自动携带 trace_id；禁止 printf 风格 `logx.Infof` 作为主要手段
- 错误字段名统一用 `logx.ErrKey` 常量（值 "err"），禁止手写 "err"/"error" 字面量（两矩阵落同一 Loki/ES）
- 后端经 `logx.SetDefault` 替换；`LOG_LEVEL` 环境变量统一生效

### 并发安全
- 禁止裸 `go func`：用 `github.com/oekit/concurrency/async` 的 GoSafe 系列（panic 被 recover）
- 共享状态 mutex / atomic 保护；包级全局可变状态用 `atomic.Pointer[T]`

### 生命周期
- 本节的「生命周期」指**组件资源生命周期**（Close 语义）；包的 **API 生命周期分级**
  （Stable / Experimental / Deprecated）是另一套机制，判定面以
  `docs/api-compat.md` + `api-lifecycle.yaml` 为准，两者不要混谈
- 组件 Close 统一 `Close(ctx) error` 签名 + sync.Once 幂等
- 应用骨架用 `github.com/oekit/bootstrap/bootstrap.Run`；**userFn 返回即服务结束，
  长驻服务必须 `<-app.Context().Done()` 阻塞**

### Option 与命名
- 函数选项模式 `XxxOption`（禁止裸 `Option`，多包 co-import 冲突）
- 导出符号 PascalCase + godoc 注释；包文档放 doc.go
- Option 非法值总则：① 构造期非法值 fail-fast（panic 或返回 error，同仓内保持一致）；
  ② nil 参数 = 显式回退默认值，不算非法；③ 运行期不可恢复错误显式上抛，不静默

### 超时默认值
- 探测类 ≤10s、治理类 ≤60s、后台任务 ≤10min；跨区间取值须在包文档声明理由

### 版本与发版
- SemVer；0.x 阶段 minor 允许 breaking——**但 Stable 级包是本仓自加的更严承诺**：
  同一 minor 线内不得 breaking，跨 minor 要改先降级并公告（见 `docs/api-compat.md`）
- **main 受分支保护，改动一律走 PR，管理员也不例外**（`enforce_admins=true`，
  直推会被 `GH006 Changes must be made through a pull request` 拒掉）
- 发版流程：建分支 → 提交 → 开 PR → CI（`Lint & Test / Lint` + `Lint & Test / Test`）
  绿 → 合入 main → **合入之后**再打 annotated tag 推远端
- tag 不走 PR（`protect-release-tags` ruleset 管的是不可删/不可改，不是审批）；
  tag 必须落在已合入 main 的 commit 上，否则 `go get` 拉到的是没进过 CI 的代码
- module 路径 = `github.com/oekit/<name>`；**改 module 路径必须同步**：
  全部 import、go.mod、README 安装行、logx caller 启发式（若涉及 logx）

### 文档
- 本仓 README 的「矩阵总览」表由脚本生成，结构变化后需重新生成
- 历史完整规范见 ekit 单体仓（git.enjoye.top/enjoydream/ekit，冻结维护）的 AGENTS.md 与 docs/

## 本仓范围

### cache 可选能力接口（pkg#839 设计评审结论）
- 9 个可选能力接口全部保留（不删除、不合并；逐接口结论与消费方清单见 README「cache 可选能力接口」）。
- 能力探测只走单源入口：单键 `GetExOrGet`、批量 `MGetExOrMGet`——新增降级读必须复用它们，禁止手写 BatchGetter/BatchHitGetter/HitGetter 类型断言降级链。

