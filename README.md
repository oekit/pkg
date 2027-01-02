# pkg

> 微工具集 44 合 1（零第三方依赖，仅标准库）——errors/bloomx/besteffort/contextx/ctxscope/container/distlock/stringx/slicex/enumx/convert/encoding/gosafe/jsonrepair/httpjson/mathx/pathx/pagination/ptrx/reflectx/secretx/shellx/timex/cache/bufiox/strmap/singleflighttest/urlguard/webhook/cli/pack/procx/tarx/resumable/auditchain/canon/sse/pii/subhub/envx/seqgate/procfs/kv/redact——procfs（v0.83.0 起新增）：/proc 读取/解析原语——PSI pressure（/proc/pressure/{cpu,memory,io}）与进程 stat/status（/proc/<pid>/{stat,status}）及通用 `label k=v` / `key: value` 行解析；文件缺失（ErrUnsupported）/字段缺行（OK 位）显式表达、绝不伪装零值，Linux 专用读取面 _linux.go 隔离、非 Linux 返回 ErrUnsupported——seqgate（v0.80.0 起新增）：按键单调序号闸 + 在途精确回滚——`Gate` 按键独立计数，`Accept` 挡下序号不递增的写入（`ErrStaleSeq` 可 errors.Is 判定），`Commit` 把已落库的序号从在途集摘除并抬成已落库地板（无它则成功序号永不离场、在途集长 run 下无界增长），`Release` 把「已接受但未落库」的序号**精确**回滚使同序号可重试（地板回落到「剩余在途值与已落库地板」的较大者而非清零——清零会让陈旧慢写畅通无阻；已落库地板永不因回滚消失），`Seed` 用已持久化事实重建基线（进程重启后闸是空的，不灌基线等于放弃这道闸）；收编自 goagent-kernel#664 的 checkpoint.SeqGate，判定语义按 kernel#724（P0）修正、既有用例整体随迁且地板语义逐条对齐——envx（v0.76.0 起新增）：K=V 环境变量清单纪律单源（逐条 K=V 形态校验 / 键冲突即拒不静默覆盖 / 确定性排序 / 错误文案只报键与序号不携值，pkg#722 收编件）；besteffort（v0.68.0 起新增）：弃子限时执行原语 Do——到点返回真实超时、fn 后台继续至自然完成（redisx#296 黑洞基准裁决收编）；kv（v0.85.0 起新增）：后端中立 KV 契约 + LocalStore（内存 LRU 实现）+ kvtest 契约套件（自 redisx/kv 迁入中立面，pkg#806）——redact（v0.95.0 起新增）：请求体/日志字段敏感信息脱敏原语（凭证全量打码 ***REDACTED***，与 stringx.Masker/pii 的定位口径分开，pkg#989/#990）

> 🌐 项目主页：**https://oekit.github.io/** · 名称由来：**O**pen **E**asy **Kit**（开源 · 易用 · 工具集合）
> 🤖 AI Agent：本仓规范与硬规则见 [AGENTS.md](AGENTS.md)；机器可读索引见 [llms.txt](https://oekit.github.io/llms.txt)（接口签名以源码为准）。

## 安装

```bash
go get github.com/oekit/pkg@v0.95.2
```

## 这个仓库做什么

`pkg` 是 oekit 的**基础工具集**：42 个小工具包合成一个 module，
覆盖错误处理、字符串/切片/类型转换、泛型容器、时间与 cron、JSON 修复、
HTTP JSON 调用、分页、glob 匹配、进程内缓存、零拷贝缓冲 IO、GC 友好只读字典、
CLI 子命令分发、迁移包容器等日常高频需求。标识与校验（uidgen/validator）已拆分至 [authx](https://github.com/oekit/authx)（原 kitx，2026-11-23 改名）。

设计原则：

- **按包编译**：import 哪个子包用哪个，go.mod 只多一条 require，二进制零冗余
- **零第三方依赖（本仓硬规则，CI 强制）**：go.mod 永不出现 require——全部子包仅依赖标准库；需要三方能力的基础工具拆独立仓（先例：validator/uidgen → [kitx](https://github.com/oekit/kitx)，2026-11-23 曾改名 authx、2027-01-01 改回 kitx）
- **生产验证**：代码源自 enjoydream 后端服务多年共用积累，带完整单元测试（51/53 包；余下 errors/panictest、kv/kvtest 为契约测试套件，由消费方驱动）；新收编子包（v0.76.0 起的 envx 等）随收编带完整单测上线，生产年限按收编起算

## 包清单

| 包 | 做什么 |
|---|---|
| `errors` | 错误链 `Wrap`/`Cause`（nil-safe）、`BizError`（业务码/HTTP 码双轨）、`Chain`/`In` 组合工具、sentinel 错误。整个矩阵的错误处理基座；子包 `errors/panictest`（v0.71.0 起）是 PanicError 三载体（pkg/core/concurrency）共享的契约测试套件（`Run` + 注入闭包，stdlib-only） |
| `bloomx` | 本地布隆过滤器：FNV-1a 双哈希、RWMutex 并发安全，缓存穿透防护/去重预检（非法入参归一默认值） |
| `contextx` | 上下文判据与兜底：`IsCancellation`/`IsCanceled`/`IsTimeout` 分类（只取消 vs 只超时）、`OrBackground` nil 兜底；把请求值交给后台任务且不继承取消/超时用 stdlib `context.WithoutCancel`（原 `ValueOnlyFrom` 已于 v0.70.0 移除） |
| `stringx` | ID 生成、关键词包含匹配、缩进、英文复数化、`{key}` 模板替换；trie 多模式替换器 `Replacer`（字面量、最长匹配）、`NewMask` 词表遮罩；`Masker` 正则脱敏（v0.16.0 起）——按**形态**分类打码（形态标签进掩码供审计读），保留首尾各 ≤4 字符作定位线索且**不可复原**（保留位封顶、不随长度变化），规则表由调用方完全提供、库不内置任何业务词表；CSV 拆分 `SplitCSVNonEmpty`（拆 + trim + 丢空项，空串返回 **nil** 而非空切片——`SplitByComma` 只是 `strings.Split`，`SplitWith` 按空白切会拆坏含空格的值）；JSON 字段级脱敏 `MaskJSONFields`（顶层对象字段值替换为固定文案：字段缺省时补上、解析失败透传 json 包**原始错误**不包装、输出经 map 字典序重序列化——既有消费方把错误文本透传到响应，包装即改文案） |
| `slicex` | `Partition` 二分组（保序）、GroupBy 等切片操作；v0.82.0 起确定性优先级排序 `Order`/`TopK`（int 优先级降序 + string key 升序平局，pkg#784）；v0.83.0 起比较器版 `OrderBy`/`TopKBy`（全序比较器，支持 float64 指标优先级与数值平局，pkg#794） |
| `container` | 泛型容器（v0.9.0 起，收编原 `collectionx`）：`Set`（集合代数并/交/差）、`Ring` 定长环形缓冲、`Queue` 阻塞队列、`SafeMap`（RWMutex）、`Map`（sync.Map 背书，读多写少）、`Slice` 并发安全切片——参考 go-kratos/kit container 设计 |
| `enumx` | 枚举：确定性顺序的 All/Values/解析（map 遍历乱序问题的解法） |
| `convert` | 字符串/数字/布尔/切片的宽容转换（脏输入友好）+ **可信代理客户端 IP 解析**（v0.25.2 起，v0.26.0 收紧）：`ResolveClientIP(remote, xff, trustedProxies)` 是**框架无关的纯函数**——XFF 从右向左跳过可信代理，伪造值不采信，直连不可信时忽略一切代理头；v0.26.0 起**默认不采信 X-Real-IP**（单跳头无法区分「代理写的」与「客户端自带的」，网关默认不写该头但透传客户端自带的 ⇒ 客户端可任意改写自己的客户端 IP，pkg#106），确需采信改用集合形态 `ResolveClientIPWithSetAndXRI`（先 `NewTrustedProxySet` 构造集合）；代理头候选值做**合法性校验与端口归一**（非法段不进返回值——任意字符串进限流/锁定键等于绕过计数桶且可污染日志，pkg#104）；裸 IP 形态的可信代理条目现在生效（此前被静默忽略：配置不生效且无告警）；`NewTrustedProxySet` 构造期解析清单、请求期零 CIDR 解析（热路径，pkg#107）；`ResolveClientIPWithSet`/`ResolveClientIPWithSetAndXRI` 是集合形态（热路径）入口，Hertz 等框架适配层复用同一份口径，不再各写一遍 |
| `encoding` | JSON 序列化助手（`UnmarshalUseNumber` 系列保留 json.Number，防 >2^53 float 精度丢失）+ FNV-1a/SHA-256 摘要与 Base64（**带填充 / 无填充（Raw）× 标准 / URL 安全**四种字母表变体齐备，JWT / OIDC / PKCE 协议段用无填充 base64url；RawURL 一族另有字节入口 `Base64RawURLEncodeBytes`/`Base64RawURLDecodeBytes`，pkg#105） |
| `jsonrepair` | LLM 输出等脏 JSON 的宽容修复链（围栏/尾逗号/单引号/括号闭合），修复永不失败——异常时回退原文；`UnmarshalLenient` 宽松模式尽力闭合截断的数组/对象（半截字符串/键位补 null/悬空逗号）并回报 partial |
| `httpjson` | 带 JSON 解析的 HTTP 调用助手 + `NormalizeBaseURL`（SDK base 配置规范化：补 scheme/去尾斜杠/去空白，v0.36.0 起） |
| `mathx` | 安全随机、平均值等统计助手 + `Unstable` 抖动值（`Around` 对称打散缓存 TTL 防雪崩 / `Upward` 单边向上，重试退避「不得早于基准」） |
| `pathx` | glob 路径匹配（`vendor/**`、`*.test`）+ 仓库相对路径清洗与 traversal 拒绝 `SanitizeRel`/`SanitizeRelStrict`（统一分隔符、消除 `.`/`..` 段，绝对路径与越出根目录一律拒绝；`/` 与 `\` 同为分隔符，跨平台同判；严格档连显式 `..` 段一并拒绝）+ **文件名**消毒 `SanitizeFileName`（展示/存储用：目录成分丢弃只取最后一段、控制字符丢弃、Windows 保留字符 `: * ? " < > |` 替换为 `_`、去首尾空白与结尾的点、空名/纯符号名回退、超长按**字节**截断并保留扩展名且不砍半个 UTF-8 字符）+ **名字**通配匹配 `MatchGlob`（`*` 可跨 `/`、`?` 匹配一个 rune——分支名/ref 名/仓库全名这类含 `/` 的对象用路径段语义答不了，「排除所有」的 `*` 会静默失效）+ **单段文件名合法性**判定 `IsSafeFileName`（判定不改写：拒分隔符、`.`/`..` 段、绝对路径、盘符与 UNC，fail-closed）+ **单星名字通配** `MatchSimpleGlob`（只有第一颗 `*` 是通配符、第二颗起按字面量、空串判不匹配、`?` 非通配——与 full-backtracking 的 `MatchGlob` 是**反语义对**，混用会静默改判） |
| `shellx` | POSIX shell **参数转义**原语（v0.27.0 起，#112）：`Quote(s)` 把任意字符串转义成**一个** shell word——POSIX 单引号包裹（单引号内 shell 不做任何解释，唯一要照顾的是引号本身：关掉、转义、重新打开）；**空串返回 `''`**（空参数仍是一个参数，丢掉会让 `cmd '' arg` 变成 `cmd arg`、参数整体错位）；`QuoteArgv(args...)` 逐个转义后空格连接。纯转义、不做策略判断（换行/越界各有各的规则，由调用方决定）。与 `pathx` 是两个不同问题——pathx 问「路径合法吗」（越界即拒绝），shellx 问「怎么写进命令行才不被 shell 解释」，路径类输入通常两道都要过；不转义的实际后果见 issue #112；v0.44.0 起补**词法事实面**（#358）：`Analyze` 把命令行切成「普通词 / 重定向运算符+目标 / 动态词标记」三类事实（`<` `<<` `<<<` `>` `>>` `2>` `&>` 等十一种重定向形态可辨、目标是否字面可判、`$()`/反引号/`<()`/`$VAR` 标 dynamic 而单引号字面不标），`HasRedirect`/`HasDynamic`/按 `; && || | &` 分段直接喂安全判定面——前缀规则判据不再被「`git status > /etc/passwd`」整类绕过（重定向以普通 token 排在 argv 后 ⇒ 只读规则放行任意写/任意执行）；#978 起补前导赋值事实（additive）：`Segment.Assigns` 列段内前导 `KEY=VAL` 赋值词（去引号文本、按出现顺序；NAME 与 `=` 未经引号/转义才成立，命令词之后的 `a=b` 是普通参数），`CommandWords()` 返回剥离前导赋值后的命令词及参数——前缀规则/白名单判据比对它（`FOO=1 rm -rf /tmp/x` 首词是 `rm`、`GIT_X=1 git status` 是 `[git status]`），`Texts()` 语义与 `Split(QuoteArgv(...))` 往返判据不变 |
| `pagination` | `PageRequest`/`PageResponse` 分页换算 + **服务级口径** `Policy`（v0.25.2 起）：默认页长/上限/超限语义由服务自己声明，零值口径等同包级默认；超限的两种语义都能表达——`OverMaxClamp`（钳到上限）与 `OverMaxFallback`（回退默认页长，响应条数不同，属可观测差异），`MaxPageSize < 0` 表示不限上限；`Walk`（v0.36.0 起）翻页聚合单源——固定 pageSize 短页即末页逐页拼接、逐页 ctx 取消检查、页错误带页码上下文不返回半截结果，`MaxWalkPages` 防呆把「上游恒返内容不同的整页」契约违例从死循环变 `ErrTooManyPages`；`WalkEach`（v0.39.0 起，**BREAKING**：首参与 fetch 形参带 ctx）流式行走——yield 逐条流出「找到即停」、页数 budget 防呆（`ErrBudgetExceeded`）、ctx 贯穿页间取消检查与 Walk 同形；两者内置伪翻页（无进展）检测（#285）——第 2 页起与上一页逐值相同即按列表末尾收手返回已收集数据，「忽略 page 参数」的服务器（Forgejo 15.0.1 实测）不再空转到哨兵报错丢全部；Walk/WalkEach 页循环共享内部内核（ctx 检查/fetch 错误包装/无进展检测/页快照/预算与短页终止单源），公共签名与语义不变 |
| `ptrx` | 指针 To/From 与安全解引用 |
| `timex`（+`cron`） | 时间格式化/解析/时间戳 + cron 表达式（`Next` 保证**严格晚于入参**，含夏令时回拨/前跳日——见 doc.go） |
| `cache` | 缓存接口 `CacheAside` + `BatchGetter` 批量能力（MGet）+ `LocalCache`/`SingleFlightCache` + 刷新检查器 `Checker`（TTL 后台刷新、失败按 failTTL 降级、并发请求合并为一次刷新）；`LocalCache` 内置 null marker 防穿透、stale-if-error、单飞、批量 MGet、时钟注入（`LocalConfig.Now`）；v0.16.0 起**可选形状**：`NoBackgroundSweep` 关闭后台清扫 goroutine（嵌入式/短命进程场景，公开 `Sweep` 手动清扫口）、`CloneOnRead` 读命中返回副本（调用方可改写返回值不污染缓存）、`EvictPolicy` 可选 LRU（默认 FIFO 写序淘汰不变）、`GetEx` 区分「未命中」与「命中但值为 nil」（既有 `Get` 签名不变，新增能力以可选接口 `Sweeper`/`HitGetter` 外置，不破坏其它后端实现）；v0.23.0 起补 `Peek` 非删除式读（可选接口 `PeekGetter` 外置——读到过期条目只算不命中、**不删除**它，stale-if-error 兜底需要那份过期真值留在表内；`SingleFlightCache` 包装 `LocalCache` 时曾因前置检查走 `Get` 惰性删除而静默废掉 `StaleIfError`，#72）；v0.24.0 起补**观测计数面** `Stats`（可选接口 `StatsProvider` 外置——命中/未命中/容量淘汰/TTL 过期回收计数，要暴露缓存指标的仓不必自写一份带计数的 TTL 缓存，#76）+ **按调用注入回源**（可选接口 `SourceInjector` 外置——`GetOrLoadWithSource`/`GetOrLoadWithSourceTTL`，回源依赖 key/调用上下文的 token·凭据类缓存不必在缓存外再包一层 key→source 注册表，单飞语义不变，#77）；v0.25.0 起修正 `SingleFlightCache` 包装 `LocalCache` 时的**观测计数口径**——一次未命中曾被前置检查（`Peek`）与回源加载路径各计一次（命中率指标失真：真实 90% 被报成 81.8%），修正后一次读恰好计入命中或未命中之一，与内层直连口径一致（#90） |
| `bufiox` | 面向协议编解码的零拷贝缓冲 IO：读侧 Next/Peek 返回缓冲视图，写侧 Malloc/WriteBinary 攒批一次 Flush（`bytes` 与 `io.Reader/Writer` 双实现） |
| `strmap` | GC 友好的只读字符串 map：键打包 + int32 哈希表 + maphash，海量静态映射（header/字典表）零 GC 扫描开销 |
| `singleflighttest` | singleflight 共享契约测试套件（internal 与 concurrency 双侧引用）：同一份断言跑不同 singleflight 实现，行为漂移即红 |
| `cli` | 框架无关、可单测的子命令分发原语（v0.16.0 起）——`App`/`Command` + 退出码约定写死在包里（0 成功 / 1 运行失败 / 2 用法错误，未知子命令与参数不合法均归 2），usage 由 `Command.Summary` 自动生成；`Run` **不读 os.Args、不调 os.Exit**，参数与 stdout/stderr 全由调用方给（因此命令逻辑可被单元测试直接调用，不必起子进程）；配套 `NewFlagSet` 把 `flag` 的错误输出重定向到调用方给的 stderr；v0.31.0 起补三件不必各写一遍的事——内建帮助（`--help`/`-h`/`help` 打印用法到 stdout、退出码 0，问帮助不是错误）、内建版本（`App.Version` 非空时 `--version`）、默认子命令（`App.Default` 非空时无参即执行它），另加子命令别名（`Command.Aliases`，名字优先于别名）与两个渲染原语 `Table`（列宽自适应，中文按两列算宽）与 `Report`（doctor 式自检清单） |
| `pack` | 迁移包容器原语（v0.16.0 起）——zip 容器 + manifest 清单（格式版本 / 来源 / 各类条数 / 每文件 SHA-256）+ JSONL 流式读写（逐行编码，不整包进内存）+ `Inspect` 体检：一次列全问题（缺文件、摘要不符、条数不符、多余文件、非法文件名）而不是遇到第一个就停，且用哨兵错误区分「包损坏」与「版本不认识」两类不可导原因；文件名净化防 zip 路径穿越 |
| `secretx` | 静态敏感凭证的信封加密原语（v0.34.0 起）——`ParseKey`（base64 + 16/24/32B 校验，错误带实际长度上下文）+ `NewBox` 构造期 fail-fast（缺钥 `ErrNoKey`，**不提供缺钥明文透传降级**）+ `Box.Seal/Open`（`"v1:"+base64(nonce‖ct)`，AES-GCM 必带认证、crypto/rand 随机 nonce、与 domain-manage 手搓形态逐字节兼容——存量数据零迁移）+ `SealWithAAD/OpenWithAAD` 绑定行 id/用途防密文挪用 + `ErrUnsupportedVersion` 版本前缀识别位（主密钥轮换缝线）+ `ErrBadCiphertext` 统一表述（密钥不匹配与密文损坏不可区分，不向日志泄露配钥关系）（#177）+ 内存态持有原语 `SecureString`/`SecureBytes`（v0.36.0 起，收编 zentao-mini/max 同源实现）——XOR 混淆存储防内存明文扫描 + Set/Clear 双向零化 + Get 副本隔离 + `EqualConstantTime`（crypto/subtle）；设计立场：内存扫描缓解而非加密，静态落库走 Box |
| `urlguard` | 出站 URL 的 SSRF 防护原语：层 1 `CheckURL` 字面量校验（私网/loopback/链路本地含云元数据 169.254.169.254/CGNAT/ULA、`.internal`/`.local`/`localhost` 域名、scheme 白名单、IPv6 特殊用途段与 NAT64 段——`64:ff9b::/96`（`64:ff9b::7f00:1` 即 127.0.0.1 的 IPv6 写法）等可指向回环/内网、exotic IPv4 字面量形态 `0x7f000001`/`127.1`/`2130706433` 一律拒——标准库解析器不认、宽松解析器当地址）；层 2 `DialFunc` 拨号包装——解析出的每个 IP 预检 + 实际 RemoteAddr 端点核对（闭合重解析 TOCTOU 窗口，覆盖 Happy-Eyeballs）；IPv4-mapped IPv6 归一；构造态豁免 `WithAllowPrivate`/`WithAllowCIDRs`/`WithAllowDomains`；精确 host 白名单 `WithExactHosts`（host[:port] 必须完全相等——后缀豁免只能"放宽某域及其子域"，钉死到具体 host 需要这一档；与豁免维度独立，命中后仍走 scheme 与私网判定）；**自定义判定钩子** `WithCheckIPFunc`/`WithCheckHostFunc`（放行型模型表达不了限制型策略——IP 白/黑名单、域名白/黑名单；注入后消费方的策略成为单一判定源，且同时作用于「预检」与「建连后端点复核」两处，重解析窗口由消费方自己的策略闭合，不必在 urlguard 之外再叠一层自有端点判定；判定顺序内置在前、自定义在后，构造态豁免只豁免内置判定、不再跳过自定义判定，#91）；与 httpx `WithDialFunc` 一行组合 |
| `procx` | 子进程治理原语（v0.38.2 起，pkg#284）：进程**树**终止（`Run`/`Command`，unix 进程组 + 跨组逃逸清扫、windows Job Object/taskkill）+ **最小环境** `WithEnv`/`ChildEnv`（白名单默认拒绝）+ 输出**封顶** `WithOutputLimit`（边读边截+继续排空，截断可判定）；v0.44.0 起子进程**内存上限**（#359）：`WithMemoryLimit`/`MemGroup`（cgroup v2 `memory.max` 创建·Attach·清理三步原语 + `MemoryLimitCapable` 问询面，换出面 `memory.swap.max` 一并封死）——兑现失败 fail closed **拒绝执行**不静默不限（手搓写错的失效形态正是「静默不限」），OOM-kill（信号杀）与自己非零退出可辨，非 Linux 如实降级不假装支持；RunDetailed 终止与 Run 统一 escapee-aware 整树终止（跨组逃逸清扫），`RunRequest.Grace` 可配宽限（0=3s 缺省） |
| `procfs` | /proc 读取/解析原语（v0.83.0 起新增，pkg#795）：PSI pressure（`ReadPressure`/`ParsePressure`，/proc/pressure/{cpu,memory,io}，cpu 无 full 行时 `Full` 为 nil、资源白名单拒绝路径穿越）+ 进程 stat（`ReadProcStat`/`ParseProcStat`，comm 按最后 `)` 切分，字段序号按 proc(5)）+ status（`ReadProcStatus`/`ParseProcStatus`，Threads/FDSize 缺行用 `ThreadsOK`/`FDSizeOK` 表达、不拿零值冒充）+ 通用 `ParseKeyValueLines`；文件缺失/字段缺行/脏值显式报错（`ErrUnsupported`、os 错误、带行号/字段名 error），纯 stdlib 无 cgo，Linux 读取面在 `_linux.go`、非 Linux 返回 `ErrUnsupported` 不炸构建 |
| `ctxscope` | 类型安全的请求级作用域传递原语（#201）：`Key[T]` 以命名空间 + 泛型参数双隔离（可作 map key / 结构体字段 / 包级变量），防跨包 key 碰撞 |
| `distlock` | 后端中立分布式锁契约单源（etcdx#123 治本侧）：`Locker` 接口 + `ErrLockNotAcquired`/`ErrLockTimeout`/`ErrLockNotHeld` 哨兵 + `WithLock` 骨架；零依赖（redisx/etcdx 各自实现，消费方只认这一个 interface 类型，`errors.Is` 跨后端分类正确） |
| `reflectx` | 反射共享原语单源（core#130 治本）：`DeepCopyValue` 深拷贝——指针环防护（按指针身份记忆、先注册再下探，环内结构共享关系原样保留） |
| `tarx` | 目录 tar 传输三件套：同口径预扫 / 流式写出 / 防御式解包（逐项预扫并点名 Zip Slip 穿越条目）+ 可选 sha256 manifest 自证（#326） |
| `webhook` | webhook 签约原语族：「收」（验签——HMAC SHA-256/384/512 多算法、hex/base64 多编码 / 时间戳防重放 / 静态令牌 / 回退组合 / per-platform 注册表；弱哈希 SHA-1/SHA-224 构造期 fail-fast 拒绝）与「发」（签名）两侧字段约定单源 + 可选事件信封（类型 + 幂等 ID + 时间戳） |
| `auditchain` | append-only 审计哈希链的纯计算内核：canonical 字段序单源 + sha256 链 + `Verify` 首断点即停，行源由宿主注入 |
| `canon` | 策略/配置面规范形指纹原语：canonical → 版本哈希 + facet diff（差异面逐项可比对），schema 升格兜底 |
| `sse` | SSE 游标回放内核与 net/http 应答器：游标窗口回放 + 「订阅先于回放」按事件 ID 去重 + 心跳注释帧 + 慢消费者断流自愈；**客户端侧对偶**（v0.77.0 起，pkg#751）：`ParseFrame`/`FrameReader` 帧解析（event/id/data 切分、跨 chunk 边界、多行 data、注释行、CRLF/CR/LF 三种行终止符）+ `ClientCursor`/`AheadOf` 游标对偶（消费侧「id <= 游标即跳过」判据，去重状态塌缩成一个整数、**内存有界 O(1)**，替代下游无界 seen 集） |
| `pii` | PII 价值模式检测与打码：大陆手机号 + 18 位居民身份证（GB/T 2260 省级码白名单 + 出生日期合法 + 顺序码非全零 + MOD 11-2 校验四重校验），键与值走同一条判定面；保守取舍——宁可漏打不可错打 |
| `subhub` | 快照式订阅表的**唯一实现**（v0.57.0 起随 pii 自 goagent-kernel 上移）：通用并发数据结构，不止 PII 一处用 |
| `gosafe` | 最小安全 goroutine 运行器：`Go` 把 fn 放进 goroutine，panic 被 recover 并记 `slog.Error`（含 panic 值与完整栈）、不上抛，进程不因后台任务炸掉；出口固定 `slog.Default().Error`（包级 var 陷阱——调用时取、不缓存）；pkg 是零内部依赖底座、不能反向引 concurrency/async 富单源，故自带最小形态（同约束的仓引本包即零新增依赖边） |
| `besteffort` | 「弃子限时」执行原语（v0.68.0 起，redisx#296 黑洞基准裁决收编）：`Do` 到点返回 `ErrTimeout`（errors.Is 可判、含 op 名）而 fn 在后台 goroutine 继续至自然完成——给「context 感知只是装饰」的调用面（redis 解锁、慢盘 IO）真实墙钟上界；取消与到点**单义可辨**（取消走静默收场、到点才走失败/降级路径）；弃子后 fn 不可回收，调用方须保证底层资源活过弃子窗口 |
| `seqgate` | 按键单调序号闸 + 在途精确回滚（v0.80.0 起新增，收编自 goagent-kernel#664 的 checkpoint.SeqGate）：`Gate` 按键独立计数（键口径为字符串，非字符串标识由调用方归一）；`Accept(key, seq)` 挡下序号不严格递增的写入并返回 `ErrStaleSeq`（errors.Is 可判定）；`Commit(key, seq)` 把已落库的序号从在途集摘除并抬成**已落库地板**（它是「在途」这一定义的唯一出口——无它则成功序号永不离场、在途集长 run 下无界增长）；`Release(key, seq)` 把「已接受但未落库」的序号**精确**回滚，地板回落到「剩余在途值与已落库地板」的较大者（**永不跌破已落库地板**）而非清零——清零会让陈旧慢写畅通无阻（恢复点静默回退）；任意回滚顺序都成立（多格在途栈，两次并发失败先后回滚都能让两次重试通过）；`Seed(key, seq)` 用已持久化事实重建基线（进程重启后闸是空的，不灌基线等于放弃这道闸；基线即已落库地板，**不受回滚影响**）；`Committed(key)` / `Pending(key)` 两个观测面（后者让「漏调 Commit」可被看见）；闸是进程内的，落库成败仍由存储层决定，存储成功必须 `Commit`、失败必须 `Release`，否则该序号重试会被永久判为陈旧 |
| `envx` | K=V 环境变量清单纪律单源（v0.76.0 起，pkg#722 收编件）：逐条 K=V 形态校验（`CheckKVEntry`/`ValidateKVList`）、键冲突即拒不静默覆盖（`MergeKVNoOverride`）、确定性排序、白名单解析（`ResolveWhitelist`/`ResolveWhitelistFrom`，严格校验唯一口径：畸形 K=V/裸键拒载 `ErrInvalidEntry`，仅报序号不携值）；类型化取值（`Bool`/`Duration`/`Int`）；错误文案只报键与序号**不携值**（值可能是宿主误放的机密）——此前纪律三件套在下游三个包各写一份（workspace/spec.go、profile/resolve.go、container runner 白名单解析） |
| `resumable` | 分片上传/断点续传**会话面**原语（v0.44.0 起，#361）：`Manager` 状态机——`Init`（秒传钩子 `DedupResolver`）/`PutChunk`（幂等分片+进度 CAS+写后存活确认）/`Complete`（合并抢占 `ClaimForMerge` 0→1 原子 + 齐全双源对账 + `MergeFunc` 流式交付）/`ListParts`（断点查询 received/missing 双清单对账）/`Abort`（归属校验）/`Sweep`（孤儿清扫）；状态面 `SessionStore`（`MemSessionStore` 内存实现）与存储面 `ChunkStore` 接口化——CAS 进度/合并抢占/断点对账/孤儿清扫四类并发坑单点化（zeus 两仓各手搓一份 700+ 行的同构状态机），业务差异只在去重键与合并落存储 |

## 快速使用

```go
import (
    "github.com/oekit/pkg/errors"
    "github.com/oekit/pkg/jsonrepair"
    "github.com/oekit/pkg/stringx"
)

// 错误链：nil-safe 包装 + kv 关联字段，Is/As 语义保持
err := errors.Wrap(io.ErrUnexpectedEOF, "read config", "path", "/etc/app.yaml")

// 脏 JSON 修复（LLM 场景）
fixed := jsonrepair.Repair(`{"name": "oekit",) `)

fmt.Println(stringx.Pluralize(3, "module")) // 3 modules
```

```go
import (
    "github.com/oekit/pkg/bufiox"
    "github.com/oekit/pkg/strmap"
)

// 零拷贝解析：Peek 定长头 → Next 出负载视图，全程无字段级拷贝
r := bufiox.NewDefaultReader(conn)
hdr, _ := r.Peek(4)                  // 零拷贝视图
_ = r.Skip(4)
payload, _ := r.Next(int(binary.BigEndian.Uint32(hdr)))
defer r.Release(nil)                 // Release 后视图失效

// GC 友好只读字典：构建后只读，Get 无 map 开销
var canon = strmap.NewStr2StrFromMap(map[string]string{
    "content-type": "Content-Type",
})
name, ok := canon.Get("content-type") // "Content-Type", true
```

## 边界

- 需要并发原语（safe-go/重试/限流）→ [concurrency](https://github.com/oekit/concurrency)
- 需要日志 → [logx](https://github.com/oekit/logx)；需要数据库 → [gormx](https://github.com/oekit/gormx)
- 本仓不依赖矩阵内任何其他模块（validator→errors、httpjson→stringx、bloomx→encoding 三条内部边除外）

## API 兼容性

每个包有明确的稳定性级别（Experimental / Stable / Deprecated），级别、
定级理由与定级版本登记在 [`api-lifecycle.yaml`](./api-lifecycle.yaml)，
口径书见 [`docs/api-compat.md`](./docs/api-compat.md)，各包 godoc 里也带
一行 `// 生命周期: <级别>` 标记。

- **Stable**：只允许 additive（新增导出符号 / 新增方法且给零值默认实现 /
  新增错误值）。改签名、改语义、改默认值、删导出符号都算 breaking。
- **Experimental**：可随时改、删、拆，**不承诺任何兼容**，升级风险自负。
- **Deprecated**：仍按 Stable 兼容，但必须给替代符号与迁移路径。

本仓处于 0.x，SemVer 允许 minor 内 breaking——分级承诺的是「什么时候可以改」，
不是「永远不能改」。降级（Stable → Experimental）是合法动作，但要走完
口径书里的降级流程并公告。

查某个包的级别：

```bash
grep -A3 'pkg: <包名>' api-lifecycle.yaml
```


## cache 可选能力接口（#839 设计评审结论）

`pkg/cache` 在核心 `Cache[T]`/`CacheAside[T]` 之外有 9 个可选能力接口。2026-12-24
设计评审结论：**9 个全部保留（不删除、不合并）**。能力探测统一走两个单源入口，
消费方不要手写「类型断言 + 降级」链：

- 单键：`GetExOrGet(ctx, c, key)` → `(值, hit, err)`（探测顺序 PeekGetter → HitGetter → Get）
- 批量：`MGetExOrMGet(ctx, c, keys...)` → `map[string]*T`（探测顺序 BatchGetter → BatchHitGetter → 逐键 GetExOrGet；**键在场 = 命中**，nil 真值命中同样在场）

| 可选接口 | 职责 | 消费方（矩阵内 / 跨 org） | 结论 |
|---|---|---|---|
| `BatchGetter[T]` | 批量取 MGet | `data/cached`、`data/twolevel`、`redisx` RedisCache 实现 | 保留 |
| `Sweeper` | 手动清扫过期条目 | `cachetest` 契约变体；跨 org go-git-platform cleanup（经装饰器转发） | 保留 |
| `HitGetter[T]` | GetEx 区分未命中与 nil 真值命中 | `data/cached`、`GetExOrGet` 单源；跨 org go-git-platform | 保留 |
| `BatchHitGetter[T]` | MGetEx 批量逐键 Hit 标志 | `cachetest` 契约变体 / 门面转发；矩阵内零生产直调 | 保留（与 BatchGetter 差在返回形态，合并即 BREAKING） |
| `PeekGetter[T]` | 非删除式读（过期条目不删） | `pkg/distlock`、`SingleFlightCache.peek`、`GetExOrGet` 首选；跨 org go-git-platform | 保留（stale-if-error 前提，不可合并） |
| `NXSetter[T]` | 原子 SetNX | `cachetest` 契约变体 / 装饰器 fail-loud 转发 | 保留 |
| `StatsProvider` | 命中率/容量观测快照 | `cachetest` 契约变体；跨 org go-git-platform 依赖 `cache.Stats` 口径 | 保留 |
| `SourceInjector[T]` | 按调用注入回源函数 | 跨 org bianque（`GetOrLoadWithSource` 两处）、octopus（`GetOrLoadWithSourceTTLKeyed`） | 保留（跨 org 生产消费，不可删） |
| `InvalidationGuard[T]` | 回填世代守卫（GenerationSnapshot/SetIfUnchanged） | `data/twolevel` v0.30.0 起构造期强制要求（缺失返回 error，无裸 Set 退化） | 保留 |

## 矩阵总览（23 活跃模块，自动生成）

| 模块 | 内容 | 矩阵内依赖 |
|---|---|---|
| [pkg](https://github.com/oekit/pkg) | 微工具集 44 合 1（errors/bloomx/besteffort/contextx/ctxscope/container/distlock/stringx/slicex/enumx/convert/encoding/gosafe/jsonrepair/httpjson/mathx/pathx/pagination/ptrx/reflectx/secretx/shellx/timex/cache/bufiox/strmap/singleflighttest/urlguard/webhook/cli/pack/procx/tarx/resumable/auditchain/canon/sse/pii/subhub/envx/seqgate/procfs/kv/redact；v0.83.0 起新增 procfs 子包——/proc 读取/解析原语（PSI pressure、进程 stat/status，缺失/缺行显式报错不伪装零值，Linux 专用读取面 _linux.go 隔离、非 Linux 返回 ErrUnsupported，pkg#795）；v0.80.0 起新增 seqgate 子包——按键单调序号闸 + 在途精确回滚（收编自 yi-nology/goagent-kernel#664 的 checkpoint.SeqGate：机制单源上提，收编只做「编排键 RunID → 键」「快照 → (键, 序号)」的泛化；⚠️ 判定语义**已按 kernel#724（P0）修正**——已落库地板与在途集分作两格（committed/inflight）并新增 Commit 出口，既有用例整体随迁且**地板语义逐条对齐**）；v0.76.0 起新增 envx 子包——K=V 环境变量清单纪律单源（逐条 K=V 形态校验/键冲突即拒不静默覆盖/确定性排序/错误文案只报键与序号不携值，pkg#722 收编件）；v0.68.0 起新增 besteffort 子包——弃子限时执行原语 Do：到点返回真实超时、fn 后台继续至自然完成（redisx#296 黑洞基准裁决收编）；v0.10.0 起 uidgen/validator 拆至独立仓（2026-11-23 改名 authx，2027-01-01 改回 kitx）；v0.57.0 起 pii/subhub 自 goagent-kernel 上移、toolname 上移后于 v0.59.0 删除归位 oagentkit）；distlock（v0.45.0 起，etcdx#123 治本侧）后端中立分布式锁契约单源——Locker 接口 + ErrLockNotAcquired/ErrLockTimeout/ErrLockNotHeld 哨兵 + WithLock 骨架，零依赖（连 oekit 内部也不依赖），redisx/etcdx 的 distlock 改为消费本包（同进程同一 interface 类型，errors.Is 跨后端正确分类）；reflectx（v0.46.0 起，core#130 治本）反射共享原语单源——DeepCopyValue 深拷贝（reflect.Value 递归 + 指针环防护：按指针身份记忆、先注册再下探、环内结构共享关系原样保留），core/config 与 pkg/pagination 两侧平行实现收敛于此；errors（v0.12.0 起）New/As/Is/Unwrap 与 stdlib 同型透传——下游哨兵/As 判定单 import 即可，类型同一性红线可完整执行；cache（v0.4.0 起）含缓存接口 CacheAside + BatchGetter 批量能力（MGet）+ LocalCache/SingleFlightCache + cachetest 契约（Run 真实时间 + RunWithClock 假时钟确定性 TTL 边界）+ Checker；LocalCache 时钟可注入（LocalConfig.Now——TTL/NullTTL 全路径确定性测试，v0.13.0 起）；v0.16.0 起 LocalCache 可选形状——NoBackgroundSweep 关闭后台清扫 goroutine（嵌入式/短命进程，公开 Sweep 手动清扫口）、CloneOnRead 读命中返回副本（调用方可改写不污染缓存）、EvictPolicy 可选 LRU（默认 FIFO 不变）、GetEx 区分未命中与值为 nil（新增能力以可选接口 Sweeper/HitGetter 外置，不破坏其它后端）；v0.23.0 起补 Peek 非删除式读（可选接口 PeekGetter 外置——读到过期条目只算不命中、不删除它，stale-if-error 兜底需要那份过期真值留在表内；SingleFlightCache 包装 LocalCache 时曾因前置检查走 Get 惰性删除而静默废掉 StaleIfError，#72）；container（v0.9.0 起，收编原 collectionx）泛型容器 Set/Ring/Queue/SafeMap + Map（sync.Map 背书）/Slice（并发安全）；mathx/jsonrepair（v0.11.0）Unstable 单边向上抖动 Upward / 宽松解析 UnmarshalLenient / 抽对象与抽数组对称原语 ExtractObject·ExtractArray（v0.18.0 起——多段数组与散文含 '{' 的数组文本不再整段作废，取首个口径与对象面一致）；timex/stringx（v0.7.0 起）时间段边界 BeginningOf/EndOf 七对（分/时/日/周/月/季/年，周起始显式参数）+ trie 多模式替换器 Replacer（最长匹配）/ NewMask 敏感词遮罩；stringx Masker（v0.16.0 起）正则脱敏——按形态分类打码（形态标签进掩码供审计读）+ 保留首尾各 ≤4 字符定位线索且不可复原（保留位封顶不随长度变化），规则表由调用方完全提供；singleflighttest（v0.8.0 起）singleflight 共享契约测试套件（internal 与 concurrency 双侧引用）；urlguard（v0.15.0 起）出站 SSRF 防护原语——CheckURL 字面量校验（私网/loopback/链路本地含云元数据 169.254.169.254/CGNAT/ULA/组播保留、.internal·.local·localhost 域名、scheme 白名单、IPv4-mapped IPv6 归一）+ DialFunc 拨号层预解析校验与实际 RemoteAddr 端点核对闭合 TOCTOU（Happy-Eyeballs 覆盖），构造态豁免 WithAllowPrivate/WithAllowCIDRs/WithAllowDomains，与 httpx WithDialFunc 一行组合（httpx#11）；cli（v0.16.0 起）框架无关可单测的子命令分发原语——App/Command + 退出码 0/1/2 写死在包里、usage 按 Summary 自动生成、不读 os.Args 不调 os.Exit（输出流全由调用方给）；pack（v0.16.0 起）迁移包容器原语——zip + manifest（格式版本/条数/每文件 SHA-256）+ JSONL 流式读写 + Inspect 体检一次列全问题并区分包损坏与版本不认识；tarx（v0.42.0 起）目录 tar 传输三件套（同口径预扫 Scan/流式写出 Write/防御式解包 Extract 跳过并点名 Zip Slip 穿越条目 + sha256 manifest 自证，#326；同波引入的 config 配置管线已随「配置双轨」治理删除——规范实现在 oekit/core/config）；v0.43.0 起三处收口——cache.Checker 构造期 fail-fast（nil refresh panic/WithClock(nil) 回退默认，#356）+ 刷新跑在 WithoutCancel 上（leader 断开不再把取消缓存成 failTTL 传染等待者，瞬态 Canceled 不入缓存，#352）+ SingleFlightCache 按调用注入路径不再按 key 合并（source 不可比较，合并即串味/丢 TTL/强刷退化；Refresh 与 load 分键，#353）；container.Ring 逻辑序归基（32 位平台高频写入不再回绕出负下标 panic，#354）；cache/pack/urlguard 三个裸 Option 改名 CheckerOption/WriterOption/GuardOption（#355，禁裸 Option 仓规收尾）；v0.44.0 起三面补齐——shellx 词法事实面 Analyze（tokenize：普通词/重定向运算符+目标/动态词三类事实分离 + HasRedirect/HasDynamic/按控制符分段，前缀规则判据不再被「git status > /etc/passwd」整类绕过，判不了就报错不尽力解析，#358）+ procx 子进程内存上限原语（WithMemoryLimit/MemGroup：cgroup v2 memory.max 创建·设置·清理 + MemoryLimitCapable 问询面，兑现失败 fail closed 拒绝执行不静默不限、OOM-kill 与非零退出可辨、换出面一并封死、非 Linux 如实降级，#359）+ resumable 分片上传/断点续传会话面（新包：会话创建/分片登记/断点查询/完成/中止/Sweep 状态机，CAS 进度·合并抢占·双源对账·孤儿清扫四坑单点化，纯内存状态面 + ChunkStore 接口化存储后端，#361）；v0.49.0/v0.50.0 起三件下沉新包——auditchain（append-only 审计哈希链内核：canonical 字段序单源 + sha256 链 + verify 首断点即停，宿主注入行源）、sse（游标回放应答器：订阅先于回放去重 + 心跳注释帧 + 慢消费者断流自愈；v0.77.0 起补客户端侧对偶——帧解析 ParseFrame/FrameReader + 消费游标去重判据 ClientCursor/AheadOf，消费侧去重状态塌缩成一个整数、内存有界 O(1)，pkg#751）、canon（策略面规范形指纹：canonical→版本哈希 + facet diff，schema 升格兜底）；v0.85.0 起新增 kv 子包——后端中立 KV 契约 + LocalStore（内存 LRU 实现）+ kvtest 契约套件（自 redisx/kv 迁入中立面，pkg#806）；redact 子包——请求体/日志字段敏感信息脱敏原语（凭证全量打码 ***REDACTED*** 不保留前后缀，与 stringx.Masker/pii 的定位口径分开，pkg#989/#990） | — |
| [logx](https://github.com/oekit/logx) | 统一日志门面（多后端可替换 + caller 归属；Sink 已迁嵌套模块 logx/sink，根包纯 stdlib）；WithFilter 脱敏/丢弃包装（FilterKey 命中键替换 ***/FilterFunc 丢整条，子 logger 保持规则）、Slogger/SlogHandler 正向桥（三方 slog 直接消费 logx 生态）、TraceHandler 任意 slog.Handler 自动注入 trace_id、NewAuditLogger 审计留痕（级别锁 Info，不受 LOG_LEVEL 降级）、LevelEnabler 热路径提前判级、ParseLogLevel 返回 (Level, error) + ParseLogLevelOr 配错退默认（v0.7.0）；优雅关停正身在 core/lifecycle.Manager（logx/shutdown 已删除，v0.5.0 起）；桥接子包 hlog/hertzlog/kitexlog 为嵌套模块按需引入 | — |
| [concurrency](https://github.com/oekit/concurrency) | 并发与流控原语（async/gopool/group/singleflight/progress/syncx/ratelimit/retry）+ window 滑动窗口 / breaker 自适应熔断（规范哨兵 ErrCircuitOpen）/ shedding CPU 自适应降载 / batch 攒批执行器（满条数/满字节/窗口去重）/ timewheel 单级时间轮；v0.5.0 起 retry 指数退避+抖动（MaxDelay 封顶/溢出饱和）、loop 周期原语（忙时丢 tick/单轮 panic 收编/FirstDelay 可打断）、async labeled RunSafe（panic 按任务标签上报）、syncx.FanInErr 逐槽错误（panic 槽显式标记）、KeyedLimiter 增强（容量护栏/RetryAfter/速率热更）并接入 pkg/singleflighttest 契约测试；v0.8.0 起 singleflight DoShared 折叠可观测（Result.Waiters）、async panic 统一收编 typed *PanicError（errors.As 可辨、携带栈）+ 实例级 Runner panic 路由、retry DelayHint（服务端 Retry-After 建议优先）+ JitterRatio 比例抖动 + retry/httpx Retryable 可重试性判定；v0.9.0 起 breaker 显式三态状态机 closed/open/half-open——冷却（WithProbeTimeout 缺省 1m）期满首个放行即半开探测、探测成功关闸清窗/失败重开、失联超时自动回收 + AbandonGen 显式放弃，GenBreaker 代绑定（AllowGen/SuccessGen/FailureGen/AbandonGen：代仅在探测放行自增、陈旧代回报整体作废、开放期失败不后移冷却）；v0.10.0 起 WithCooldown 独立业务冷却期（缺省回落 probeTimeout）+ WithConsecutiveFailures 连续失败计数触发（与速率型并联，补低 QPS 信号，对齐 Envoy consecutive_5xx）；v0.11.0 起 ratelimit Lockout 防爆破锁（fail2ban 形态：滑窗失败计数→阈值锁定拒绝 LockDuration→成功 Reset 清零/到期自解，CheckLocked 返回剩余时长）；v0.12.0 起 retry/httpx RetryableWithHeaders（403 + Retry-After/X-RateLimit-Remaining 头感知可重试判定，HeaderSource 零依赖抽象）、syncx FanInLimit 受限并发扇出（固定 worker 防下游过载）+ FanInLimitCtx（v0.14.0，ctx 感知：ctx 已取消未启动项 fn 一次不调、剩余槽快速排空 Canceled、在飞项照常落槽）、ratelimit WithTokenClock 时钟注入；v0.13.0 起 breaker 熔断期收敛到探测级（forcePass 强制探活 + 冷却期满半开探测，其余拒绝——SRE 公式退役为 closed→open 触发器，WithConsecutiveFailures 触发后流量真停）+ State()/State 枚举可观测出口；v0.16.0 起 ratelimit NewKeyedLimiterByFunc[K]——factory func(K) Limiter 按 key 定配额（一个管理器按接口维度分档位，NewKeyedLimiterOf 零破坏随迁；未登记 key 拿 factory 兜底档的坑已在 doc 点名，#31）；v0.17.0 起 KeyedLimiter.Create 护栏内原子登记（表满先回收空闲与 Allow 同路、仍满拒绝计 OverCapHits、已存在不覆盖——热更走 Replace；解决 ByFunc factory 库锁内调用致消费方锁序倒置，#33）；v0.18.0 起 retry.DoValue 泛型伴生——**带返回值的重试**（`DoValue[T](ctx, cfg, fn func(attempt int) (T, error))`；`Do` 改为**委托给** `DoValue`——退避序列/抖动/MaxDelay 封顶/DelayHint 优先/Retryable 门控/ctx 取消**只有一份实现**，杜绝「同一个仓里两份实现」；失败返回**零值**与最后一次错误） | [logx](https://github.com/oekit/logx)、[pkg](https://github.com/oekit/pkg) |
| [core](https://github.com/oekit/core) | 应用基建件——governance 治理 schema、config 配置加载（LoadBootstrap/LoadDotEnv/Get* 系、default/env/range/options tag 校验、OverlaySource 多源叠加热更、ApplyEnvOverlay env 优先 12-factor 形态）、transport 协议无关传输上下文（Transporter/Header/Server·Client ctx 存取，仅标准库）、chain 中间件链（Handler/Middleware/Chain/Recovery/Timeout，与 nns-endpoint.Endpoint 同形）、lifecycle 契约 + Manager 优雅关停（自 logx/shutdown 迁入，日志 *slog.Logger——core 不再依赖 logx）、network IP 工具、version；v0.9.0 起 config FieldSet 显式提供集合（yaml 显式 port:0 不再被 default/env 覆盖——LoadBootstrap 默认接线，免全量指针化）+ require tag（必须 yaml/env 提供，缺失列全并附 env 提示）+ v0.9.1 修 yaml:,inline 字段在 FieldSet 下漏标记（inline 叶子显式零值曾被 default 覆盖）；v0.9.2 env 卫生改纯静态（仅格式/重名，移除依赖进程环境的拼写冒烟检查——误报 PATH/HOME、漏无人设置的真拼错，core#8），命名一致性走 LintEnvNaming 诊断 / WithEnvNamingLint 可选 fail-closed / ignorederived="true" 豁免；v0.10.0 起 config **严格模式**——`LoadBootstrap[T](envFlag string, opts ...LoadOption)` 传 `config.WithStrict()` 开启：未知键**拒载**（不再静默忽略），错误带**嵌套路径** + **该层合法键清单** + **近似拼写建议**（`UnknownKeyError`）；默认行为不变，严格模式显式开启；v0.11.0 起 config 加载入口按来源拆开——`LoadFile`（**任意路径**：CLI -config 路径、容器内固定挂载位）+ `Unmarshal`（**字节源**：API 下发 / 模板渲染 / 测试夹具），与 `LoadBootstrap`（etc/ 约定）共享**同一条解码线**，因此严格模式诊断面（嵌套路径 / 合法键清单 / 拼写建议）**与来源无关**；`LoadBootstrap` 行为与错误文案逐字不变 | [concurrency](https://github.com/oekit/concurrency)、[logx](https://github.com/oekit/logx)、[pkg](https://github.com/oekit/pkg) |
| [kitx](https://github.com/oekit/kitx) | 标识与校验（2027-01-01 自 authx 改回 kitx；2026-11-23 曾自 kitx 改名 authx 以消除与 RPC 框架仓 kitex 的一字之差）——uidgen（Snowflake 全局单例+Extract 元数据、RFC 4122 v4 UUID（收编 pkg/stringx.UUIDv4 全矩阵单源，kitx#528/#531）、RandomHex/RandomString 拒绝采样随机串）+ validator（go-playground/validator v10 接口化门面：struct tag 校验/自定义规则注册/ValidationError Unwrap 为 BizError 400 对接 middleware.Fail）+ hash（v0.2.0 起非密码学哈希助手 Md5Hex/Md5Bytes——缓存键/幂等键/短唯一 code，格式稳定承诺，pkg 2026-09-15 治理移除弱哈希后 kitx 侧收编 pkg#10），自 pkg v0.10.0 拆出 | [logx](https://github.com/oekit/logx)、[pkg](https://github.com/oekit/pkg) |
| [metrics](https://github.com/oekit/metrics) | Prometheus 门面 + 弹性指标族 | [core](https://github.com/oekit/core) |
| [tracing](https://github.com/oekit/tracing) | OpenTelemetry 追踪 + trace_id 真相源（v0.3.0 起 OTLP 双协议导出：gRPC 缺省 / HTTP，Config.Protocol + Headers，切换协议不丢传播器/指标/旧 provider 关闭） | [logx](https://github.com/oekit/logx)、[pkg](https://github.com/oekit/pkg) |
| [registry](https://github.com/oekit/registry) | 注册发现核心（provider 无关 SPI：Registrar/Discoverer/Subscriber/ConfigStore + 实例模型 + netutil）+ sdbridge + registrymocks——**根仓零第三方依赖**；Nacos 实现与 Nacos 配置源已拆成嵌套模块（v0.5.0 起：registry/nacosimpl、registry/nacos——nacos-sdk-go 重依赖隔离在此，实测单独引入即拖 63 个第三方模块，不隔离时只要 SPI 接口的消费方也会被连带拖入） | [concurrency](https://github.com/oekit/concurrency)、[core](https://github.com/oekit/core)、[logx](https://github.com/oekit/logx)、[pkg](https://github.com/oekit/pkg) |
| [gormx](https://github.com/oekit/gormx) | SQL/GORM 全家——连接池增强、框架无关 CRUD Service、仓储（原 oekit/gorm，v0.3.0 更名） | [logx](https://github.com/oekit/logx)、[pkg](https://github.com/oekit/pkg) |
| [redisx](https://github.com/oekit/redisx) | Redis 全家——客户端封装（根包）、分布式缓存 cache/、分布式锁 distlock（Locker 同形可互换；Renew 手动续期（false=锁丢失，不进 Locker 接口保 etcdx 互换）+ WithAutoRenew 覆盖 TryLock 自动续期（v0.8.0 feat!：此前组合不续期）；Semaphore ZSET 槽位信号量（v0.8.0：Acquire 同 identifier 幂等刷新 + Lua 内原子清过期槽崩溃自愈、Renew 仅未过期槽可续、Cleanup 返条数、无 Redis 降级 fail-fast））、分布式限流 ratelimit（Lua 三态 + 故障本地兜底）；v0.9.0 起 distlock Lockout 分布式防爆破锁（Redis 侧 fail2ban：滑窗失败计数→阈值锁定 Penalty→Reset 清零，与 concurrency/ratelimit.Lockout 进程内孪生——多实例共享计数是存在理由；惩罚只按首次触发计算、nil client fail-fast 不降级，#6） | [concurrency](https://github.com/oekit/concurrency)、[logx](https://github.com/oekit/logx)、[pkg](https://github.com/oekit/pkg) |
| [etcdx](https://github.com/oekit/etcdx) | etcd 全家——客户端封装（根包：生产默认值/Health 探活/Close(ctx) 幂等）、registry 注册发现实现（SPI 对接 registry/nacos 链路：Lease KeepAlive 注册 + 丢约指数退避自动重注册、prefix Watch 订阅推送、ConfigStore KV 配置监听）、distlock 分布式锁（Session+concurrency.Mutex 公平排队，接口与 redisx/distlock.Locker 同形可互换，可选无 etcd 降级放行） | [concurrency](https://github.com/oekit/concurrency)、[logx](https://github.com/oekit/logx)、[pkg](https://github.com/oekit/pkg)、[registry](https://github.com/oekit/registry) |
| [data](https://github.com/oekit/data) | 数据访问门面——复刻 ekit data/ 能力面：cache/rediscache/crud/datatypes/distlock/gormrepo/gormx/redisx/cachetest 九子包 re-export（timertask 门面壳 v0.25.0 起拆除——零消费方的门面跟版税）（类型同一，实现住 pkg 与各子仓）+ cached 缓存读写编排（写后失效/事务提交后失效/查询缓存版本号失效/GetByIDs 批量点读 MGet 快路径/bloom 防穿透）+ twolevel 两级缓存与跨实例失效广播（v0.7.0 起本仓唯二非 re-export 实现）；v0.15.0 起壳跟随源仓演进——cache 壳补 LocalCache 可选形状（EvictPolicy/Sweeper/HitGetter）、cachetest 壳补 5 个契约套件入口（套件 8 → 13 场景）、v0.18.0 起 cache 壳补 PeekGetter 别名 + cachetest 壳补 2 个 stale-if-error 契约入口（套件 13 → 15 场景）、timertask 壳的 Redis 形态随源仓 v0.2.0 迁至嵌套模块 timertask/redis（壳不再转发 RedisBackend/ShardManager，Redis 形态直接依赖该嵌套模块）；all/ 聚合模块已废弃 retract | [concurrency](https://github.com/oekit/concurrency)、[gormx](https://github.com/oekit/gormx)、[logx](https://github.com/oekit/logx)、[pkg](https://github.com/oekit/pkg)、[redisx](https://github.com/oekit/redisx) |
| [httpx](https://github.com/oekit/httpx) | HTTP 客户端 + 负载均衡——服务发现/熔断（规范哨兵 ErrCircuitOpen）/重试/指标/OTel 透传；loadbalance Selector 形态（RoundRobin/Random/Weighted/一致性哈希权重感知虚拟副本/p2c 自适应——EWMA 经 DoneFunc 回写建立、Err 计 1s 惩罚；WithFilter 按元数据过滤；v0.4.0 起 Balancer 全家族删除无兼容路径）；codec 注册制编解码器（json 内置 + form 表单，DoCodec 请求按 codec 序列化、响应按 Content-Type 反查回退请求 codec）；v0.6.0 起 net/http 桥接层 NewRoundTripper/StdClient——存量标准库外呼一行 Transport 接入熔断/重试/指标/链路（重试缺省关显式开、非 2xx 非错误、hop-by-hop 隔离，#8）；v0.8.0 起 SafeDialFunc/WithSafeDial 出站 SSRF 防护胶水（判定单源 pkg/urlguard v0.15.0：解析 IP 全量预检 + 实际 RemoteAddr 端点核对闭合重解析 TOCTOU、Happy-Eyeballs 覆盖，构造态豁免；v0.7.0 内置的独立 httpx/urlguard 实现收敛删除，#11） | [concurrency](https://github.com/oekit/concurrency)、[logx](https://github.com/oekit/logx)、[metrics](https://github.com/oekit/metrics)、[pkg](https://github.com/oekit/pkg)、[registry](https://github.com/oekit/registry)、[tracing](https://github.com/oekit/tracing) |
| [network](https://github.com/oekit/network) | 轻量网络客户端——WebSocket/NATS/MQ 抽象、连接与流工具 | [concurrency](https://github.com/oekit/concurrency)、[logx](https://github.com/oekit/logx)、[pkg](https://github.com/oekit/pkg)、[tracing](https://github.com/oekit/tracing) |
| [timertask](https://github.com/oekit/timertask) | 分片定时任务（FNV-1a、心跳续约）；v0.1.5 起可选可靠投递 DeliveryAtLeastOnce（租约 + Ack + 可见性超时；过期租约回扫重投/死信、停机 best-effort 收租，v0.1.7 接入生命周期真正生效）；v0.2.0 起 **Redis 后端迁至嵌套模块 timertask/redis**（根包不再引 go-redis/logx/concurrency，require 仅 pkg——import timertask 与 import timertask/local 的模块依赖面均无 redis，纯 stdlib 嵌入式场景可用）+ **新增 local 子包 cron 调度器 Scheduler**（表达式复用 pkg/timex/cron 不另写一份；并发度/CatchUp 补跑/退出语义明确，FakeClock 假时钟驱动、触发点序列可确定性断言） | [pkg](https://github.com/oekit/pkg) |
| [middleware](https://github.com/oekit/middleware) | Hertz 标准中间件栈（模块根 mw，双层目录已收平）+ contrib 桥接 + hmw + SheddingMiddleware 自适应降载 + chainmw 子包（transport 感知框架无关中间件，基于 core/chain+transport：Recovery 带 panic 隔离上报钩子 WithRecoveryReporter、AccessLog skip+redact+自定义字段、MetadataPropagate——kitex 经 kitex/chainmw.ToKitex 复用同一实现，根包 Recovery/AccessLog 已薄壳化复用 chainmw 内核、下游 handler 可经 transport.FromServerContext 读协议无关传输信息）；v0.6.0 起 accesslog 凭证路径脱敏（WithAccessLogRedactPathPrefixes）、ratelimit 默认 KeyFunc 去端口（连接桶→地址桶）；v0.11.0 起 WithAccessLogSink 落库 sink（AccessRecord{Method,Path,Status,Latency,ClientIP,UserAgent,TraceID} 与日志同源、c 同传可读业务键、error/panic 只记 Warn 不影响主链路、SkipPaths 命中不触发）+ chainmw.WithSink 内核同构（kitex 随 ToKitex 获得）+ StackConfig.DisableResponseWrap 响应自管一键形态（TraceID→Recovery→AccessLog）与 AccessLogOptions 透传 + doc/README「适用边界」段（响应契约统一 vs handler 自管的推荐组合，#18）；v0.12.0 起 AccessLog panic 恢复点产出记录（AccessRecord.Panic 标记 + Err 摘要，Hertz status 按 Recovery 缺省 500）后按原值重抛——panic 请求不再零访问记录，sink/kitex 桥接同步留痕，#20；v0.13.0 起 accesslog 内建日志可关闭/改道（WithAccessLogSilent 只采不写、WithAccessLogLogger 注入宿主 logger 避免双写；静默下 skip/redact/sink/panic 记录照常），内核 chainmw.WithSilent 同构（kitex 随 ToKitex 获得），#38 | [concurrency](https://github.com/oekit/concurrency)、[core](https://github.com/oekit/core)、[kitx](https://github.com/oekit/kitx)、[logx](https://github.com/oekit/logx)、[metrics](https://github.com/oekit/metrics)、[pkg](https://github.com/oekit/pkg)、[registry](https://github.com/oekit/registry)、[tracing](https://github.com/oekit/tracing) |
| [k8s](https://github.com/oekit/k8s) | Kubernetes 客户端封装——RESTConfig/Clientset/DynamicClient 构建（显式 kubeconfig → KUBECONFIG 显式意图 → in-cluster 自动 → ~/.kube/config 逐级回退，QPS/Burst 限流默认 50/100、负值=禁用客户端限流）+ leaderelection 子包 Lease 选主简化封装（OnStartedLeading/OnStoppedLeading/OnNewLeader 回调，主备单活，仅要求 Lease CRUD 权限；失权与 ctx 取消并存时失权优先上抛 ErrLostLeadership，续约失败与取消同窗不掩蔽） | [logx](https://github.com/oekit/logx)、[pkg](https://github.com/oekit/pkg) |
| [nns](https://github.com/oekit/nns) | NNS 服务治理客户端——provider 无关发现/配置/实例缓存 | [concurrency](https://github.com/oekit/concurrency)、[core](https://github.com/oekit/core)、[logx](https://github.com/oekit/logx)、[pkg](https://github.com/oekit/pkg)、[registry](https://github.com/oekit/registry) |
| [nns-endpoint](https://github.com/oekit/nns-endpoint) | NNS 端点工厂——per-service 熔断、换实例重试、gRPC 池 | [concurrency](https://github.com/oekit/concurrency)、[httpx](https://github.com/oekit/httpx)、[logx](https://github.com/oekit/logx)、[metrics](https://github.com/oekit/metrics)、[nns](https://github.com/oekit/nns)、[pkg](https://github.com/oekit/pkg)、[registry](https://github.com/oekit/registry) |
| [bootstrap](https://github.com/oekit/bootstrap) | 应用生命周期引导——New(WithServiceName/WithShutdownTimeout/WithBeforeServe) + Run(fn) + healthz；App.Ready/ReadyChan/IsReady 就绪门（幂等并发安全）——嵌套 bootstrap/nacos 自 v0.3.0 起 NNS 注册延迟到 Ready 之后（server 就绪 → userFn 触发 Ready → 才进注册中心）、关停序 nns 反注册先于 server 关闭；就绪门漏接时可观测——nacos 看门狗超时打 ERROR 点明「服务不会注册到注册中心」（WithReadyTimeout 可调）+ NNSComponent.RegistrationState() 暴露注册阶段（pending/registered/failed/skipped/shutdown）；Metrics/Tracing 在嵌套模块 bootstrap/obs | [concurrency](https://github.com/oekit/concurrency)、[core](https://github.com/oekit/core)、[logx](https://github.com/oekit/logx)、[pkg](https://github.com/oekit/pkg) |
| [hertz](https://github.com/oekit/hertz) | Hertz 运行时集成（模块根扁平化）——日志桥接、生命周期、SSE/health/metrics、适配器、OTel、crudh/validatorh（基于 kitx/validator）/versionh（原 handler 微库收编）；RunServer 变参就绪门 WithOnReady（TCP 探活可建连后回调，探活超时按启动失败优雅关机；缺省超时 5s 经 WithReadyProbeTimeout 调整——探活目标默认由 server 自动解析的单个监听地址（Options.Addr；空则 Listener 地址），可用 WithReadyProbeAddr 显式覆盖（对齐 kitex WithReadyAddr，端口归属预检）），配合 bootstrap Ready 实现 NNS 延迟注册；transportx（hertz→core/transport 同构适配器）+ chainmw 桥接 | [bootstrap](https://github.com/oekit/bootstrap)、[concurrency](https://github.com/oekit/concurrency)、[core](https://github.com/oekit/core)、[kitx](https://github.com/oekit/kitx)、[logx](https://github.com/oekit/logx)、[metrics](https://github.com/oekit/metrics)、[middleware](https://github.com/oekit/middleware)、[nns](https://github.com/oekit/nns)、[pkg](https://github.com/oekit/pkg)、[registry](https://github.com/oekit/registry)、[tracing](https://github.com/oekit/tracing) |
| [kitex](https://github.com/oekit/kitex) | Kitex 生态——日志桥接、治理热更、生命周期、BizError 桥接、kitexotel、istio（xDS 动态熔断，原 istio 微库收编）；RunServer 变参就绪门（WithOnReady/WithReadyAddr/WithReadyProbeTimeout）+ chainmw.ToKitex（core/chain.Middleware → kitex 中间件，与 hertz 共享 middleware/chainmw 实现）+ transportx | [bootstrap](https://github.com/oekit/bootstrap)、[concurrency](https://github.com/oekit/concurrency)、[core](https://github.com/oekit/core)、[logx](https://github.com/oekit/logx)、[metrics](https://github.com/oekit/metrics)、[nns](https://github.com/oekit/nns)、[pkg](https://github.com/oekit/pkg)、[registry](https://github.com/oekit/registry)、[tracing](https://github.com/oekit/tracing) |
| [workflow](https://github.com/oekit/workflow) | 组合式流程编排——串行/并行/异步/条件分支 + Hook AOP | [concurrency](https://github.com/oekit/concurrency)、[logx](https://github.com/oekit/logx)、[pkg](https://github.com/oekit/pkg) |
> 依赖严格自底向上；微库已合并为 pkg，旧微库仓已删除。

> 本仓在矩阵中的位置与依赖见上表「矩阵内依赖」列。历史沿革：源自 ekit 单体库
> （git.enjoye.top/enjoydream/ekit v0.34.0，冻结维护），2026-10 拆分为独立 module。

## License

MIT — 见 [LICENSE](LICENSE)
