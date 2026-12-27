// Package urlguard 提供出站 URL 的 SSRF（Server-Side Request Forgery）防护原语，
// 供「出站目标是用户自配 URL」的服务（webhook 接收器：钉钉/飞书/企微机器人、
// 告警接入通道等）复用（[oekit/httpx#11](https://github.com/oekit/httpx/issues/11)）。
//
// 两层防护缺一不可：
//
// 层 1 CheckURL——URL 字面量校验：host 直接写私网/loopback IP、
// .internal/.local/localhost 约定域名、非 http(s) scheme 一律拒绝，挡住低成本探测。
//
// 层 2 DialFunc——拨号层包装：host 解析出的**每一个** IP 都过 CheckIP（DNS rebinding /
// 劫持场景，URL 层对它无能为力），全部放行才调底层拨号；建连成功后再核对实际
// RemoteAddr——预检与真实端点之间的重解析窗口（TOCTOU）被端点核对闭合，
// Happy-Eyeballs 双栈竞争的胜出路径同样被覆盖。
//
// 默认阻断范围：未指定地址（0.0.0.0/8、::）、loopback（127.0.0.0/8、::1）、
// RFC1918 私网（10/8、172.16/12、192.168/16）、链路本地（169.254/16——含云元数据端点
// 169.254.169.254、fe80::/10）、CGNAT（100.64/10）、ULA（fc00::/7）、组播/保留
// （224/4、240/4、ff00::/8、192.0.0.0/24、TEST-NET 192.0.2.0/24·198.51.100.0/24·
// 203.0.113.0/24、基准测试 198.18.0.0/15）；域名 .internal / .local / .localdomain /
// localhost（含子域）。
// IPv4-mapped IPv6（::ffff:10.0.0.1）先归一化为 IPv4 再判定；IPv4-translated
// 块 ::ffff:0:0:0/96（RFC 2765 SIIT——::ffff:0:127.0.0.1 即 127.0.0.1 的
// translated 写法）不走 To4 归一（To4 只认规范 mapped 形态），由阻断清单
// 显式整段阻断（#919）。
//
// IPv6 特殊用途段与 NAT64 段同样阻断：64:ff9b::/96（NAT64 well-known prefix——
// 64:ff9b::7f00:1 即 127.0.0.1 的 IPv6 写法）、64:ff9b:1::/48（NAT64 local-use）、
// 100::/64（discard-only）、2001::/32（Teredo）、2001:2::/48（benchmarking）、
// 2001:10::/28（ORCHID）、2001:20::/28（ORCHIDv2）、2001:db8::/32（文档段）、
// 2002::/16（6to4——可内嵌任意 IPv4，含私网/回环）、3fff::/20（RFC 9637 文档段，
// IPv6 侧 TEST-NET）、5f00::/16（RFC 9602 SRv6 SID）、100:0:0:1::/64（RFC 9780
// dummy prefix）——后三条是 IANA 注册表在 #75 收口之后新登记的条目（#297），
// 对账现状：oekit/core/network 已改引本清单单源（core#132，其本地清单已删）——本清单是唯一事实源，不再双向对账（2026-12-01 基础族审计勘误：原注记的对账关系已随收敛消失）。
//
// exotic IPv4 字面量形态（0x7f000001 / 0177.0.0.1 / 127.1 / 2130706433）一律拒绝：
// 标准库 net.ParseIP 不认它们，但宽松解析器（cgo resolver 的 inet_aton 语义、
// 浏览器 URL 解析器）会当地址——写面放行等于把判定推给拨号层，构成回环绕过路径。
//
// 非 ASCII host 同理 fail-closed（pkg#266）：判定前先做确定性折叠——WHATWG URL
// 的域分隔符（。．｡ → .）、全角数字/拉丁字母/连字符（NFKC 兼容映射）；折叠后
// 仍含非 ASCII 的一律拒绝（IDN/圈号等不做 DNS 解析判定）。浏览器与 node 的
// URL 解析器会把 `127。0。0。1` / `１２７.0.0.1` 归一成 127.0.0.1 再连接，
// 纯 ASCII 判定面对它们全部失明——「看不懂的名字一律不允许指向内网判定放行」。
// 带非 ASCII 域名的合法出站目标请调用方先自行做 IDNA（punycode）转换再传入。
//
// IPv6 zone 后缀（http://[::1%25lo]/、http://[fe80::1%25eth0]/）同样按地址部分
// 判定：net.ParseIP 不认 zone，不剥掉就等于整段跳过 IP 字面量判定——loopback、
// 链路本地、ULA、IPv4-mapped 全能以 zone 形态绕过。zone 只决定走哪块网卡，
// 不改变连的是哪个地址。
//
// 构造态豁免：WithAllowPrivate / WithAllowCIDRs / WithAllowDomains（豁免
// 命中域的约定域后缀与内置私网/保留段判定，写面与拨号面同源，#296）。
// **精确 host 白名单**：WithExactHosts —— "host 必须完全等于管理员配的那个 host"
// 这类判据在放行型模型下没有对应表达（后缀豁免只能放宽域及其全部子域，无法钉死
// 到具体 host），它与豁免维度独立可叠加，且命中后仍走 scheme 与私网判定。
//
// **自定义判定钩子**：WithCheckIPFunc / WithCheckHostFunc —— 放行型模型表达不了
// 消费方常见的限制型策略（白名单只放行我的网段 / 黑名单屏蔽这些网段 / 域名
// 白黑名单）。注入后消费方的策略成为**单一判定源**，且同时作用于「预检」与
// 「建连后端点复核」两处——重解析窗口（DNS rebinding / TOCTOU）由消费方自己
// 的策略闭合，不必在 urlguard 之外再叠一层自有端点判定。判定顺序：内置在前、
// 自定义在后；构造态豁免只豁免内置判定，不再跳过自定义判定。
//
// # 错误分类表（#390；nil 返回 = 放行；哨兵全部 errors.Is 可判，链全程 %w 透传）
//
//   - ErrBlockedRange——地址命中缺省阻断网段（私网/loopback/链路本地/保留段）：
//     防护拦截面；
//   - ErrBlockedDomain——host 命中阻断域名后缀（localhost/.internal/.local 族）：
//     防护拦截面；
//   - ErrExoticLiteral——exotic IPv4 字面量形态（宽松解析器会当地址）：防护拦截
//     面，无条件执行不受构造态豁免影响（pkg#236）；
//   - ErrSchemeNotAllowed——scheme 不在白名单：配置类（出站配置写错），与防护
//     拦截分流到不同告警/指标面；
//   - ErrNotInExactHosts——未命中 WithExactHosts 精确白名单：配置类（清单维护
//     遗漏/环境差异）；
//   - ErrNonASCIIHost——非 ASCII host 无法确定性折叠（pkg#266 fail-closed）：
//     输入形态类，调用方先自行做 IDNA（punycode）转换再传入。
//
// DialFunc 的拒绝以 "urlguard: dial ... blocked: <哨兵>" 包装透出，哨兵经
// errors.Is 照旧可判。
//
// Guard 在 New 之后只读，可并发共享。仅依赖标准库（pkg 零第三方依赖红线）。
//
// # 已知边界
//
//   - 代理：DialFunc 的签名拿不到「目标 host」（http.Transport.Proxy 生效时
//     DialContext 收到的是**代理**地址），因此拨号层校验的是代理的 IP、真实目标的
//     DNS 从头到尾没被 IP 级校验过。走代理时必须先过 CheckURL（层 1），
//     且代理自身不在阻断网段内。
//   - 自定义传输：端点复核只认 TCP / UDP / IP 三种 net.Addr；其他实现
//     （自定义 conn）取不到 IP ⇒ 该次端点复核跳过。
//
// 用法（webhook 出口一行接入，[httpx](https://github.com/oekit/httpx) 的
// WithDialFunc 直接组合）：
//
//	g, err := urlguard.New()                       // 缺省全阻断；测试环境
//	// g, err := urlguard.New(urlguard.WithAllowPrivate()) // 打本机 mock server 用
//	if err != nil { ... }
//	if err := g.CheckURL(webhookURL); err != nil { ... }   // 层 1：入参校验
//	hc := &http.Client{Transport: &http.Transport{ DialContext: urlguard.SafeDialFunc(nil) }}
//	// 或与 httpx 组合：httpx.WithDialFunc(g.DialFunc(nil))
//
// 生命周期: Stable——同一 minor 线内只允许 additive 变更（新增导出符号 / 新增方法且给零值默认实现 / 新增错误值）；跨 minor 的破坏性变更须先降级并公告（判定规则与流程见 docs/api-compat.md，逐包理由见 api-lifecycle.yaml）。
package urlguard

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/oekit/pkg/errors"
)

// DialFunc 与 httpx/net 的拨号函数同形（标准库形态），可直接互相包装。
type DialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// blockedDomainSuffixes 是缺省阻断域名后缀（小写；host 等于后缀或以其为点分后缀均命中）。
var blockedDomainSuffixes = []string{"localhost", "internal", "local", "localdomain"}

// defaultSchemes 是 CheckURL 缺省允许的 scheme。出站 webhook 场景下 file://、
// gopher:// 等一律拒绝；需要收窄或替换白名单用 WithAllowedSchemes 显式覆盖
// （该选项是替换语义，配了就**不再**保留缺省 http/https）。
var defaultSchemes = []string{"http", "https"}

// Guard 是 SSRF 防护器：New 之后只读，可并发共享。
type Guard struct {
	allowPrivate  bool
	rawAllowCIDRs []string // New 里解析，文法非法 fail-fast
	allowCIDRs    []*net.IPNet
	allowDomains  map[string]struct{} // 小写；命中语义 = 等于或点分后缀
	schemes       map[string]struct{} // 小写
	schemesSet    bool                // WithAllowedSchemes 是否显式配置（true = 不再装缺省集）
	lookup        func(ctx context.Context, host string) ([]net.IP, error)

	// 精确 host 白名单（WithExactHosts）：与 allowDomains 是不同维度——
	// allowDomains 是"放宽某些域的私网/约定域阻断"，exactHosts 是"只允许这些
	// host"。exactEnabled 区分"未启用该维度"与"启用了但清单为空"（后者 fail-closed）。
	exactEnabled  bool
	rawExactHosts []string // New 里解析，文法非法 fail-fast
	exactHosts    map[exactHost]struct{}

	// 自定义判定钩子（pkg#91）：消费方自己的出站策略成为**单一判定源**。
	//
	// checkIPFunc 作用于所有 IP 判定点——拨号层预检（解析出的每个 IP）、
	// 建连后的真实端点核对（RemoteAddr）、以及 URL 层的 IP 字面量判定：
	// 消费方的策略因此在「预检」与「建连后端点复核」两处都生效，重解析窗口
	// （DNS rebinding / TOCTOU）由**同一套策略**闭合。
	//
	// checkHostFunc 作用于所有 host 判定点——CheckHost、CheckURL、以及拨号层
	// 的目标 host。
	checkIPFunc   func(net.IP) error
	checkHostFunc func(host string) error
}

// exactHost 是精确白名单条目：host（小写、去尾点、去 IPv6 方括号）+ 端口
// （portNoPort = -1 表示该条目未指定端口）。
type exactHost struct {
	host string
	port int
}

// portNoPort 表示"未指定端口"，与端口 0 区分。
const portNoPort = -1

// GuardOption 配置 Guard（pkg#355：禁裸 Option——多包 co-import 冲突）。
type GuardOption func(*Guard)

// WithAllowPrivate 放行全部内网/loopback 地址——仅供测试环境打本机 mock server；
// 生产构造不要使用。
//
// 豁免口径（pkg#236 收敛）：只豁免**内置网段（CIDR）判定**——exotic IPv4
// 字面量形态（2852039166 / 0177.0.0.1 / 0x7f000001 / 127.1 等）仍无条件拒绝。
// 打本机请写标准点分十进制（127.0.0.1 / [::1]）——宽松解析器（inet_aton
// 语义）对 exotic 形态的解析行为不可控，字面量形态判定不随本豁免放开。
func WithAllowPrivate() GuardOption {
	return func(g *Guard) { g.allowPrivate = true }
}

// WithAllowCIDRs 按网段显式豁免（如内网 webhook 端点 "10.20.0.0/16"）。
// 网段文法非法时 New 报错。
func WithAllowCIDRs(cidrs ...string) GuardOption {
	return func(g *Guard) { g.rawAllowCIDRs = append(g.rawAllowCIDRs, cidrs...) }
}

// WithAllowDomains 按域名豁免（小写化后保存；命中语义 = 等于或点分后缀，
// "example.com" 同时放行 "api.example.com"；不支持通配符前缀，写根域即可）。
// 前导点条目（nginx 风格 ".example.com"）与命中语义同义——「域及其子域」
// ——构造期剥掉前导点入库（#322：此前原样保存，运行期后缀匹配拼成
// "..example.com" 永不命中普通域名，豁免配置静默落空）。
//
// 豁免是**两半**（#296 收口），且写面（CheckURL/CheckHost）与拨号面
// （DialFunc）同源生效：
//   - ① 约定域后缀阻断（.internal/.local/localhost 等）——host 面短路；
//   - ② 内置私网/保留段阻断——命中域解析出的 IP（以及 host 为 IP 字面量的
//     路径）不再因落在 blockedCIDRs 被拒。
//
// ②是文档承诺过的那半（"放宽某些域的私网/约定域阻断"），此前只有 ① 生效：
// 自建内网服务（解析到 10/8 的自建 GitLab/webhook 是该选项的主要用例）写面
// 放行、拨号面拒绝——同一 Guard 两个面结论相反，调用方被迫改用更宽的
// WithAllowCIDRs("10.0.0.0/8")（把整个网段对所有 host 放开，破坏最小权限）。
//
// 边界（与 allowPrivate 豁免同口径，pkg#236/#91）：
//   - 只豁免**内置**判定——自定义钩子（WithCheckIPFunc/WithCheckHostFunc）
//     照常执行，豁免不跳过消费方策略；
//   - exotic IPv4 字面量闸门无条件先跑，不随本豁免放开；
//   - 公开的 CheckIP 无 host 上下文，**不**享受本豁免（豁免是 host 维度的，
//     CheckIP 只拿得到 IP）——豁免通道在 CheckURL/CheckHost/DialFunc。
func WithAllowDomains(domains ...string) GuardOption {
	return func(g *Guard) {
		if g.allowDomains == nil {
			g.allowDomains = map[string]struct{}{}
		}
		for _, d := range domains {
			// 前导点剥掉（#322）：".localhost" 与 "localhost" 命中语义同义
			// （等于或点分后缀），原样保存会让 inAllowDomains 的后缀匹配
			// 拼成 "..localhost" 永不命中——豁免写了等于没写。
			d = strings.TrimLeft(canonicalHost(d), ".")
			if d != "" {
				g.allowDomains[d] = struct{}{}
			}
		}
	}
}

// WithAllowedSchemes 覆盖 CheckURL 的 scheme 白名单（缺省 http/https）。
//
// **替换语义**（#562）：本选项配置后，缺省 http/https 不再保留，只允许参数
// 列出的 scheme——WithAllowedSchemes("https") 表示「只允许 https」，http://
// 会被 ErrSchemeNotAllowed 拒绝（此前是追加语义：静默保留缺省 http/https，
// 「只允许 https」这类收窄策略写了等于没写）。多次传入时**最后一次生效**。
//
// 参数为空 = 一个 scheme 都不允许（fail-closed 的 deny-all），与「未配置」
// （缺省 http/https）是两种不同状态，由构造期的 schemesSet 标志区分。
func WithAllowedSchemes(schemes ...string) GuardOption {
	return func(g *Guard) {
		g.schemesSet = true
		g.schemes = make(map[string]struct{}, len(schemes))
		for _, s := range schemes {
			if s = strings.ToLower(strings.TrimSpace(s)); s != "" {
				g.schemes[s] = struct{}{}
			}
		}
	}
}

// WithExactHosts 精确 host 白名单：出站目标的 authority（host[:port]）必须
// **完全等于**列表中某项，否则一律拒绝。与 WithAllowDomains（后缀豁免）
// 语义独立、可叠加——两者是不同维度：WithAllowDomains 定"哪些域放宽私网等
// 阻断"，WithExactHosts 定"只允许哪些 host"。
//
// 为什么需要这一档：WithAllowDomains 只能"放宽"某个域及其全部子域，无法
// "钉死"到具体 host。而放行型模型下（默认只阻断私网/loopback/保留段/
// 约定域名），白名单外的任意公网域默认放行——"host 必须精确等于管理员配的
// 那个 URL 的 host"（webhook 出口签名绑 host、内部平台 API 出口多一个子域
// 就多一个未审计入口、凭据与端点绑定）在既有配置里根本没有对应表达。
//
// 判定位置：CheckURL 的 scheme 白名单之后、私网判定之前。命中白名单**不等于**
// 放行私网——钉死的 host 仍要满足 scheme 白名单与私网/保留段判定。
//
// 比较口径：
//   - host 大小写不敏感、尾点不敏感（DNS 语义）；
//   - 端口按数值比较且**参与比较**——配置不带端口时 URL 必须也不带端口
//     （"https://h:443" 与 "https://h" 不是同一个字面量，按字面判不命中；
//     宁可严，不替调用方猜默认端口）；
//   - userinfo 不参与比较：url.Parse 已把 "https://h@evil.com/" 的 userinfo
//     拆开，authority 是 "evil.com"——这正是"钉死 host"要挡的逃逸形态。
//
// 条目文法：host[:port]（IPv6 字面量用方括号形态 "[::1]:8080"）。空串、含
// 路径/空白/用户信息、端口非法或越界时 New 报错（fail-fast，不带病运行）。
//
// 未设置本选项时行为与既有完全一致；设置了但清单为空 = 一个 host 都不许
// （fail-closed）。
//
// 注意：白名单只在 URL 层判定。DialFunc 做的是 IP 级判定（DNS rebinding /
// TOCTOU 闭合），不参与白名单比对——拨号层的 addr 是实际拨号地址（默认端口
// 已补齐），按字面比对会误杀正常配置。
func WithExactHosts(hosts ...string) GuardOption {
	return func(g *Guard) {
		g.exactEnabled = true
		g.rawExactHosts = append(g.rawExactHosts, hosts...)
	}
}

// WithCheckIPFunc 注入**自定义 IP 判定**（pkg#91）：返回 nil = 放行，非 nil
// = 拒绝。
//
// 为什么需要这一档：urlguard 是**纯放行型**防护——缺省阻断私网/loopback/
// 保留段与约定域名后缀，除此之外的公网地址一律放行。它现有的三个 IP 维度
// 都无法表达消费方常见的出站策略：
//
//   - WithAllowCIDRs：语义是「豁免私网阻断」，不是「限制到这些网段」——
//     白名单外的任意公网 IP 仍默认放行；
//   - blockedCIDRs：固定私网清单，没有运行时追加拒绝项的入口；
//   - 整个包没有端口维度。
//
// 而消费方的出站防护通常是**两段式**：写面校验（请求发起前解析一次 DNS 按
// 自己的策略判定 URL）+ 建连层复核（拨号时解析、再按同一套策略判定**真实
// 连到的端点 IP**）。第 2 段不是冗余——第 1 段解析 DNS 与真正建连之间存在
// 重解析窗口（DNS rebinding / TOCTOU），攻击者可在窗口内把 A 记录切到内网
// 地址：校验层看到公网 IP、建连落到内网 IP。
//
// 注入本钩子后，消费方的策略成为**单一判定源**：拨号层预检与建连后的真实
// 端点核对用的是同一个判定（Guard.DialFunc 已有的骨架：解析 → 预检 → 建连
// → 以真实 conn.RemoteAddr() 复核），重解析窗口由消费方自己的策略闭合，
// 不必在 urlguard 之外再叠一层自有端点判定。
//
// 判定顺序：**内置判定在前、自定义判定在后**。内置的私网/保留段阻断仍是
// 兜底（fail-closed），自定义判定在其之后叠加（可白名单也可黑名单）。
//
// ⚠️ 构造态豁免的语义收敛（pkg#91）：WithAllowPrivate / WithAllowCIDRs
// 只豁免**内置**的私网/保留段阻断，**不再跳过自定义判定**——注入钩子后，
// 豁免不再意味着"整个 IP 判定被短路"。未注入钩子时行为与既有完全一致。
//
// 入参是**归一化后**的 IP：IPv4-mapped IPv6（::ffff:10.0.0.1）已归一化为
// IPv4（与内置判定同一形态），消费方无需自己处理 mapped 绕过。
//
// 钩子可能被调用多次：拨号层对解析出的**每个** IP 各调一次（预检），
// 建连成功后对真实端点再调一次（复核），URL 层的 IP 字面量判定也会调。
// 钩子应是无副作用的纯判定。
func WithCheckIPFunc(fn func(net.IP) error) GuardOption {
	return func(g *Guard) { g.checkIPFunc = fn }
}

// WithCheckHostFunc 注入**自定义 host 判定**（pkg#91）：返回 nil = 放行，
// 非 nil = 拒绝。语义与 WithCheckIPFunc 同构，只是维度是 host 而非 IP。
//
// 为什么需要这一档：host 维度同样只有「放宽型」入口——WithAllowDomains 是
// "放宽某些域的私网/约定域阻断"，WithExactHosts 是"只允许这些 authority"，
// 没有"限制到这些域"的常规白/黑名单入口（域名后缀豁免表达不了黑名单）。
//
// 判定顺序：内置判定在前（精确白名单 → 字面量判定），自定义判定在后。
//
// 入参是**归一化后**的 host（小写、去尾点、去 IPv6 方括号），与 CheckHost
// 的入参口径一致。IP 字面量同样以字符串形式传入（本维度不区分地址与域名）。
//
// 钩子可能被调用多次：CheckHost / CheckURL / 拨号层各判定一次。钩子应是
// 无副作用的纯判定。
func WithCheckHostFunc(fn func(host string) error) GuardOption {
	return func(g *Guard) { g.checkHostFunc = fn }
}

// New 构造 Guard。CIDR 文法非法时报错（fail-fast，不带病运行）。
func New(opts ...GuardOption) (*Guard, error) {
	g := &Guard{
		lookup: defaultLookup,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(g)
		}
	}
	// scheme 白名单（#562）：未显式配置时装缺省 http/https；WithAllowedSchemes
	// 是替换语义（schemesSet=true 时由选项自己装入，可能是空集 = deny-all）。
	if !g.schemesSet {
		g.schemes = make(map[string]struct{}, len(defaultSchemes))
		for _, s := range defaultSchemes {
			g.schemes[s] = struct{}{}
		}
	}
	for _, raw := range g.rawAllowCIDRs {
		_, n, err := net.ParseCIDR(strings.TrimSpace(raw))
		if err != nil {
			return nil, errors.Wrapf(err, "urlguard: invalid CIDR %q", raw)
		}
		g.allowCIDRs = append(g.allowCIDRs, n)
	}
	if g.exactEnabled {
		g.exactHosts = make(map[exactHost]struct{}, len(g.rawExactHosts))
		for _, raw := range g.rawExactHosts {
			eh, err := parseExactHost(raw)
			if err != nil {
				return nil, errors.Wrapf(err, "urlguard: invalid exact host %q", raw)
			}
			g.exactHosts[eh] = struct{}{}
		}
	}
	return g, nil
}

// defaultGuard 是缺省 Guard 的包级单例（#380）：IsBlockedURL /
// SafeDialFunc 此前每次调用都 New + 建两张 map——热路径上的纯浪费。Guard
// 在 New 之后只读、可并发共享（包文档承诺），缺省构造无选项输入不可能
// 失败，sync.OnceValue 惰性建一次即可。
var defaultGuard = sync.OnceValue(func() *Guard {
	g, err := New()
	if err != nil {
		// 不可达：缺省构造无 rawAllowCIDRs/rawExactHosts 输入，文法校验
		// 无从失败。留 panic 而非吞错，构造逻辑改动时当场炸出来。
		panic(fmt.Sprintf("urlguard: default guard construct failed: %v", err))
	}
	return g
})

// IsBlockedURL 用缺省 Guard 做层 1 字面量校验（等价 New().CheckURL）。
// nil 返回 = 放行。内置拒绝可经 ErrBlockedRange / ErrBlockedDomain /
// ErrExoticLiteral 哨兵判定（#380）。
func IsBlockedURL(raw string) error {
	return defaultGuard().CheckURL(raw)
}

// SafeDialFunc 用缺省 Guard 包装拨号函数（等价 New().DialFunc(next)）。
// next 为 nil 时用 net 的默认拨号。
func SafeDialFunc(next DialFunc) DialFunc {
	return defaultGuard().DialFunc(next)
}

// CheckIP 判定单个 IP 是否可放行（nil 返回 = 放行）。
// IPv4-mapped IPv6 先归一化为 IPv4 再判定；IPv4-translated（::ffff:0:a.b.c.d）
// 由内置清单的 ::ffff:0:0:0/96 整段阻断（#919）。
//
// 判定顺序（pkg#91）：**内置判定在前、自定义判定在后**——内置的私网/保留段
// 阻断是兜底（fail-closed），自定义判定（WithCheckIPFunc）在其之后叠加。
// 构造态豁免（WithAllowPrivate / WithAllowCIDRs）只豁免内置判定，不再跳过
// 自定义判定。
//
// 本方法**无 host 上下文**（#296）：WithAllowDomains 的私网豁免在此不生效
// ——豁免是 host 维度的，CheckIP 只拿得到 IP；域名维度的豁免通道在
// CheckURL / CheckHost / DialFunc（内部经 checkIPForHost 携带 host）。
func (g *Guard) CheckIP(ip net.IP) error {
	return g.checkIPForHost("", ip)
}

// inAllowDomains 判定 host 是否命中 allowDomains（等于或点分后缀），
// 与 checkHostLiteral 的豁免分支同口径。host 为空串恒不命中（allowDomains
// 的 key 经 canonicalHost 归一，空串不入表）。
func (g *Guard) inAllowDomains(host string) bool {
	if _, ok := g.allowDomains[host]; ok {
		return true
	}
	for d := range g.allowDomains {
		if strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

// checkIPForHost 是 CheckIP 的 host 上下文变体（#296）：host 命中
// allowDomains 时豁免内置网段判定——allowDomains 承诺「放宽某些域的私网/
// 约定域阻断」，此前只有约定域那半在 host 面生效，IP 面仍把写面放行的
// 内网解析结果拒掉（写面/拨号面结论相反）。host 为空串即公开 CheckIP 的
// 无上下文形态（不豁免）。
//
// 豁免口径：与 allowPrivate 一致（pkg#236/#91）——只豁免**内置**网段
// （CIDR）判定；exotic 字面量闸门在 host 面无条件先跑（不进本函数），
// 自定义 checkIPFunc 在其后照常执行。
func (g *Guard) checkIPForHost(host string, ip net.IP) error {
	if ip == nil {
		return errors.New("urlguard: nil ip")
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4 // ::ffff:a.b.c.d 归一化，防 mapped 绕过
	}
	// 1. 内置判定：缺省阻断网段（构造态豁免只作用在这一层）
	if !g.allowPrivate && !g.inAllowCIDRs(ip) && !g.inAllowDomains(host) {
		for _, n := range blockedCIDRs {
			if n.Contains(ip) {
				// 哨兵（#380）：防护拒绝与网络故障可编程区分。
				return fmt.Errorf("%w: %s is in blocked range %s", ErrBlockedRange, ip, n)
			}
		}
	}
	// 2. 自定义判定（消费方策略，单一判定源）
	if g.checkIPFunc != nil {
		if err := g.checkIPFunc(ip); err != nil {
			return errors.Wrapf(err, "urlguard: ip %s rejected by policy", ip)
		}
	}
	return nil
}

// inAllowCIDRs 判定 IP 是否落在构造态豁免网段内（WithAllowCIDRs）。
func (g *Guard) inAllowCIDRs(ip net.IP) bool {
	for _, n := range g.allowCIDRs {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// CheckHost 判定主机名/IP 字面量是否可放行（nil 返回 = 放行）。
// host 不带端口；大小写与尾点不敏感。
//
// 配了 WithExactHosts 时：host 必须命中白名单中**不带端口**的条目——
// CheckHost 的入参没有端口，端口级条目无法被它确认（否则 CheckURL 已按
// authority 命中端口级条目的 URL 会被这里误杀）。未命中一律拒绝。
func (g *Guard) CheckHost(host string) error {
	host = canonicalHost(host)
	if host == "" {
		return errors.New("urlguard: empty host")
	}
	if g.exactEnabled {
		if err := g.checkExact(host, ""); err != nil {
			return err
		}
	}
	return g.checkHostLiteral(host)
}

// checkHostLiteral 是 CheckHost 的字面量判定部分（不含精确白名单维度），
// 供 CheckURL 复用——CheckURL 已在 authority 级完成白名单判定。
//
// 判定顺序（pkg#91）：内置判定在前（非 ASCII 折叠/fail-closed → IP 字面量 →
// 私网/约定域阻断），自定义 host 判定（WithCheckHostFunc）在后。
//
// 非 ASCII host（pkg#266）：先做确定性折叠（UTS46 映射的判定面子集——WHATWG
// URL 的四个域分隔符、全角数字/拉丁字母/连字符），折叠后仍含非 ASCII 的一律
// 拒绝（fail-closed）。此前判定面只覆盖 ASCII：`127。0。0。1`（U+3002）、
// `127．0．0．1`（U+FF0E）、`１２７.0.0.1`（全角数字）经浏览器/node 的
// WHATWG URL 规范化都是 127.0.0.1，而 net.ParseIP 与词法判定对它们全部返回
// nil/false ⇒ 落进「普通域名」分支交给 DNS——「判定放行 + 客户端连回环」。
func (g *Guard) checkHostLiteral(host string) error {
	if host == "" {
		return errors.New("urlguard: empty host")
	}
	folded, ok := foldHostForGuard(host)
	if !ok {
		// 哨兵（#390）：输入形态类，调用方应先做 IDNA 转换再传入。
		return fmt.Errorf("%w: host %q", ErrNonASCIIHost, host)
	}
	// 折叠产物再剥尾点（#413）：全角尾分隔符（。．｡ → .）的折叠发生在
	// canonicalHost 的剥点**之后**——`127.0.0.1。` 归一后是 `127.0.0.1.`，
	// 折叠产物若不再剥点，net.ParseIP 返回 nil、exotic 判据按 5 段早退，
	// 判定落到「普通域名」分支 ⇒ 同一目标加一个全角尾点即从拒到放。
	host = strings.TrimRight(folded, ".")
	if host == "" {
		return errors.New("urlguard: empty host")
	}
	if ip := net.ParseIP(stripIPv6Zone(host)); ip != nil {
		// IP 字面量带 host 上下文判定（#296）：host 命中 allowDomains 时
		// 豁免内置网段判定——CheckURL/CheckHost 的字面量分支与拨号面同源。
		return g.checkIPForHost(host, ip)
	}
	// exotic IPv4 字面量：标准库解析器不认，但宽松解析器（cgo resolver 的
	// inet_aton 语义、浏览器 URL 解析器）会当地址——字面量层直接拒，
	// 不把它推给 DNS（判据见 looksLikeExoticIPv4）。
	//
	// 本闸门**无条件执行**（pkg#236）：不受 allowPrivate 豁免——豁免语义是
	// 「只豁免内置网段（CIDR）判定」，不是「豁免字面量形态判定」。此前它排在
	// allowPrivate 短路之后，allowPrivate 消费方可经十进制整型字面量
	// （2852039166 = 169.254.169.254）访问云 metadata：写面跳过闸门放行 →
	// cgo 解析器按 inet_aton 语义解出链路本地地址 → CheckIP 在 allowPrivate
	// 下豁免全部内置网段 → 完整走通。宽松解析器行为不可控，字面量形态判定
	// 必须先于一切豁免（allowPrivate 消费方要打本机请写标准点分十进制）。
	if looksLikeExoticIPv4(host) {
		// 哨兵（#380）；本闸门无条件执行，不随 allowPrivate 豁免（pkg#236）。
		return fmt.Errorf("%w: host %q is an exotic IPv4 literal form", ErrExoticLiteral, host)
	}
	if g.allowPrivate {
		return g.checkHostPolicy(host)
	}
	// allowDomains 命中（等于或点分后缀）：短路约定域后缀阻断（豁免的
	// ①半）；私网那半（②）由 IP 判定点的 checkIPForHost 同口径豁免。
	if g.inAllowDomains(host) {
		return g.checkHostPolicy(host)
	}
	for _, suffix := range blockedDomainSuffixes {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			// 哨兵（#380）：防护拒绝与网络故障可编程区分。
			return fmt.Errorf("%w: host %q uses blocked domain %q", ErrBlockedDomain, host, suffix)
		}
	}
	return g.checkHostPolicy(host)
}

// checkHostPolicy 是 host 维度的自定义判定（WithCheckHostFunc，pkg#91）——
// 在内置 host 判定通过之后执行。未注入钩子时恒放行。
func (g *Guard) checkHostPolicy(host string) error {
	if g.checkHostFunc == nil {
		return nil
	}
	if err := g.checkHostFunc(host); err != nil {
		return errors.Wrapf(err, "urlguard: host %q rejected by policy", host)
	}
	return nil
}

// ipv4PartKind 是 IPv4 字面量单段的进制种类。
type ipv4PartKind int

const (
	ipv4PartDecimal ipv4PartKind = iota // 十进制
	ipv4PartOctal                       // 八进制（前导 0）
	ipv4PartHex                         // 十六进制（前导 0x）
)

// foldHostForGuard 对 host 做**确定性**折叠（UTS46 映射的判定面子集，#266），
// 返回折叠结果与是否可全量映射：
//
//   - 域分隔符：U+3002（。）、U+FF0E（．）、U+FF61（｡）→ "."——WHATWG URL
//     host 解析器认这四个分隔符（含 ASCII "."），浏览器/node 会先归一再连；
//   - 全角数字 U+FF10–U+FF19 → 0-9（NFKC 兼容映射）；
//   - 全角拉丁字母 U+FF21–U+FF3A / U+FF41–U+FF5A → 小写 ASCII（canonicalHost
//     本就把 host 小写化，折叠直接落小写口径）；
//   - 全角连字符 U+FF0D → "-"。
//
// 其余非 ASCII 码点（含 ①②⑦ 这类 NFKC 可解的圈号）一律 ok=false——**拒绝**
// 而不是猜：圈号数字/带变音的 IDN 等「无法确定性映射」的名字，宽松解析器能
// 归一成什么不可控，看不懂的名字不允许指向内网判定放行（fail-closed）。纯
// ASCII 输入零开销直返。
func foldHostForGuard(host string) (string, bool) {
	if isASCII(host) {
		return host, true
	}
	var b strings.Builder
	b.Grow(len(host))
	for _, r := range host {
		switch {
		case r < 0x80:
			b.WriteRune(r)
		case r == 0x3002 || r == 0xFF0E || r == 0xFF61:
			b.WriteByte('.')
		case r >= 0xFF10 && r <= 0xFF19: // 全角数字 → 0-9
			b.WriteByte(byte('0' + r - 0xFF10))
		case r >= 0xFF21 && r <= 0xFF3A: // 全角大写拉丁 → 小写
			b.WriteByte(byte('a' + r - 0xFF21))
		case r >= 0xFF41 && r <= 0xFF5A: // 全角小写拉丁
			b.WriteByte(byte('a' + r - 0xFF41))
		case r == 0xFF0D: // 全角连字符
			b.WriteByte('-')
		default:
			return "", false
		}
	}
	return b.String(), true
}

// isASCII 判断 s 是否纯 ASCII。
func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// looksLikeExoticIPv4 判定 host 是否是「宽松解析器会当成 IPv4 地址、但
// net.ParseIP 不认」的 exotic 字面量形态：
//
//	0x7f000001      十六进制 32 位        → 127.0.0.1
//	0177.0.0.1      八进制逐段            → 127.0.0.1
//	127.1           两段式（末段 24 位）  → 127.0.0.1
//	2130706433      十进制 32 位          → 127.0.0.1
//
// 写面放行不等于能连上，但它把判定推给了拨号层：拨号层同样是 net.ParseIP == nil
// ⇒ 走 DNS 解析 ⇒ 这类形态在 cgo resolver（inet_aton 语义）下会被解析成
// 127.0.0.1 ⇒ 写面放行 + 拨号层放行 = 一条回环绕过路径，而本包的定位正是
// 「SSRF 防护的单源判定」。
//
// 口径（fail-closed）：命中即拒，不解码成 IPv4 再走范围判定——cgo resolver
// 语义更宽，字面量层防护必须 fail-closed（同族 oagentkit/guardx/egress 的
// looksLikeExoticIPv4 同款）。正常点分十进制由 net.ParseIP 先判，不走这里。
//
// 空段形态（#413）同样按候选处理：`127..0.1`、折叠后尾点残留的
// `127.0.0.1.`（5 段含空段）此前因 parseIPv4Part("") 早退整段判 false，
// 落进「普通域名」分支——含空段的名字不是合法域名（DNS 必失败）也不是
// 合法 IP，按 fail-closed 一律拒绝而不是交给 DNS。
func looksLikeExoticIPv4(host string) bool {
	parts := strings.Split(host, ".")
	if len(parts) == 0 {
		return false
	}
	// 空段先于段数上限判定（#413）：`.8.8.8.8` 是 5 段、`1.2.3.` 是 4 段含空——
	// 含空段的名字既不是合法域名（DNS 必失败）也不是合法 IP，一律按候选处理
	// （fail-closed），不因段数超限早退漏进「普通域名」分支。
	for _, p := range parts {
		if p == "" {
			return true
		}
	}
	if len(parts) > 4 {
		return false // inet_aton 最多四段
	}
	nonDecimal := false
	for _, p := range parts {
		kind, ok := parseIPv4Part(p)
		if !ok {
			return false // 不是 IPv4 字面量候选（正常域名走 DNS 路径）
		}
		if kind != ipv4PartDecimal {
			nonDecimal = true
		}
	}
	// 段数 < 4 也是 inet_aton 可解析的形态（末段补齐到 16/24/32 位）；
	// 任一段带八进制/十六进制标记同样是非十进制形态。
	return nonDecimal || len(parts) < 4
}

// parseIPv4Part 判定单段是否为 inet_aton 接受的数字形态，返回其进制种类；
// 不接受时 ok=false（该 host 不是 IPv4 字面量候选）。
func parseIPv4Part(part string) (ipv4PartKind, bool) {
	if part == "" {
		return 0, false
	}
	if len(part) > 2 && (part[0] == '0') && (part[1] == 'x' || part[1] == 'X') {
		for i := 2; i < len(part); i++ {
			if !isHexDigit(part[i]) {
				return 0, false
			}
		}
		return ipv4PartHex, true
	}
	for i := range len(part) {
		if part[i] < '0' || part[i] > '9' {
			return 0, false
		}
	}
	if len(part) > 1 && part[0] == '0' {
		return ipv4PartOctal, true
	}
	return ipv4PartDecimal, true
}

// isHexDigit 判定是否为十六进制数字字符。
func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

// CheckURL 做层 1 字面量校验（nil 返回 = 放行）：scheme 必须在白名单内，
// host 走 CheckHost。仅校验字面量——DNS rebinding 场景必须配合 DialFunc（层 2）。
//
// 配了 WithExactHosts 时，URL 的 authority（host[:port]）必须完全命中白名单，
// 否则在 scheme 校验之后、私网判定之前拒绝。
func (g *Guard) CheckURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return errors.Wrapf(err, "urlguard: parse url")
	}
	scheme := strings.ToLower(u.Scheme)
	if _, ok := g.schemes[scheme]; !ok {
		// 哨兵（#390）：配置类拒绝，与 SSRF 尝试（ErrBlockedRange 等）分流。
		return fmt.Errorf("%w: %q", ErrSchemeNotAllowed, scheme)
	}
	host := u.Hostname() // 去端口；IPv6 字面量为去括号形式
	if g.exactEnabled {
		if err := g.checkExact(host, u.Port()); err != nil {
			return err
		}
	}
	return g.checkHostLiteral(canonicalHost(host))
}

// DialFunc 返回层 2 拨号包装：解析出的每个 IP 先过预检（任一命中阻断即不建连，
// fail-fast 且错误可读），建连成功后再核对实际 RemoteAddr——两道校验之间的
// 重解析窗口被端点核对闭合。next 为 nil 时用 net 默认拨号。
func (g *Guard) DialFunc(next DialFunc) DialFunc {
	if next == nil {
		var d net.Dialer
		next = d.DialContext
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, errors.Wrapf(err, "urlguard: split %q", addr)
		}
		canon := canonicalHost(host)
		// host 字面量判定（pkg#91 / pkg#204）：拨号层也走与 CheckHost 同源的
		// checkHostLiteral，而不是只跑消费方钩子。消费方可能只挂 DialFunc
		// （不挂 CheckURL），此时内置约定域判定不能缺席——否则只要
		// `foo.local` / `x.internal` / `localhost` 解析出的 IP 不在私网段，
		// 拨号层就完全放行，而同一目标经 CheckURL 是被拒的。
		//
		// 复用而非重写是有意的：内置后缀判定、exotic IPv4 字面量判定、
		// allowDomains 优先与 allowPrivate 短路，四条规则各写一份必然漂移，
		// 而漂移的形态是「写面拒绝、拨号面放行」这种最难发现的不一致。
		if herr := g.checkHostLiteral(canon); herr != nil {
			return nil, errors.Wrapf(herr, "urlguard: dial %q blocked", addr)
		}
		// resolve 也用归一后的 canon（#867）：原始 host 的 FQDN 尾点
		// （example.com.）会让 looksLikeExoticIPv4 按空段误判成 exotic IPv4
		// 字面量——写面（层 1）放行、拨号面拒绝，两面结论分裂。
		ips, err := g.resolve(ctx, canon)
		if err != nil {
			return nil, err
		}
		// IP 预检带 host 上下文（#296）：allowDomains 命中域解析到私网段时
		// 豁免内置网段判定——写面放行的目标，拨号面结论必须一致。
		for _, ip := range ips {
			if cerr := g.checkIPForHost(canon, ip); cerr != nil {
				// %w（#380）：与同函数 :733 的字面量拒绝同口径——防护拒绝
				// 的哨兵（ErrBlockedRange 等）经链透传，调用方 errors.Is 可判。
				return nil, errors.Wrapf(cerr, "urlguard: dial %q blocked", addr)
			}
		}
		conn, err := next(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		// 端点核对（authoritative）：预检解析与拨号器实际解析之间可能被重解析，
		// 以真实 RemoteAddr 为准；不合规立即关闭连接。
		// TCP / UDP / IP 三种连接都要复核——此前只认 *net.TCPAddr，UDP 连接
		// 的端点复核被整段跳过（TOCTOU 窗口对 UDP 完全敞开）。
		// 端点复核同样带 host 上下文（#296）：豁免按 host 维度闭合，两处
		// IP 判定点口径一致。
		if ra := conn.RemoteAddr(); ra != nil {
			if ip := addrIP(ra); ip != nil {
				if err := g.checkIPForHost(canon, ip); err != nil {
					_ = conn.Close()
					// %w（#380）：端点复核的拒绝同样是防护拦截，哨兵照旧可判。
					return nil, errors.Wrapf(err, "urlguard: dial %q blocked: connected endpoint %s violates guard", addr, ip)
				}
			}
		}
		return conn, nil
	}
}

// resolve 解析 host 为全部 IP：IP 字面量直接返回（不做 DNS）；域名走 lookup
// （缺省 net.DefaultResolver）。解析失败原样返回错误。
func (g *Guard) resolve(ctx context.Context, host string) ([]net.IP, error) {
	if ip := net.ParseIP(stripIPv6Zone(host)); ip != nil {
		return []net.IP{ip}, nil
	}
	// exotic IPv4 字面量：标准库解析器不认 → 本会走 DNS 解析，但宽松解析器
	// （cgo resolver 的 inet_aton 语义）会把它当地址（127.1 → 127.0.0.1）。
	// 字面量层直接拒，不把它推给 DNS——拨号层与写面同源判定。
	// 与 checkHostLiteral 的闸门同口径**无条件执行**（pkg#236）：不受
	// allowPrivate 豁免——allowPrivate 只豁免网段判定，不豁免字面量形态判定。
	if looksLikeExoticIPv4(host) {
		return nil, fmt.Errorf("%w: host %q is an exotic IPv4 literal form", ErrExoticLiteral, host)
	}
	addrs, err := g.lookup(ctx, host)
	if err != nil {
		return nil, errors.Wrapf(err, "urlguard: resolve %q", host)
	}
	return addrs, nil
}

func defaultLookup(ctx context.Context, host string) ([]net.IP, error) {
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	ips := make([]net.IP, 0, len(addrs))
	for _, a := range addrs {
		ips = append(ips, a.IP)
	}
	return ips, nil
}

// canonicalHost 把 host 归一为判定口径：小写、去空白、去全部尾点、去 IPv6
// 方括号（#413：此前只剥一个 ASCII 尾点——`localhost..` 剥完还剩
// `localhost.`，双尾点变体从「阻断」翻成「放行」；DNS 语义的「尾点不敏感」
// 本就是剥全部尾点，FQDN 多尾点不是合法名字）。
func canonicalHost(host string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	host = strings.TrimRight(host, ".")
	host = strings.TrimPrefix(host, "[")
	host = strings.TrimSuffix(host, "]")
	return host
}

// stripIPv6Zone 剥掉 IPv6 字面量的 zone（"%eth0" / "%lo"）。
//
// net.ParseIP 明确不认 zone（Go 文档："does not accept zones"），而 url.Parse
// 后的 u.Hostname() 会保留它——`http://[::1%25lo]/` 的 hostname 是 `::1%lo`
// （Go 把 %25 还原成 %）。不剥掉就直接 ParseIP 会得到 nil ⇒ IP 字面量判定
// 整段跳过 ⇒ loopback / 链路本地 / ULA / IPv4-mapped 全部能以 zone 形态绕过
// （实测：[::1%lo]、[fe80::1%eth0]、[fc00::1%eth0]、[::ffff:127.0.0.1%eth0]
// 全部放行，而无 zone 的 [::1] 被正确阻断）。
//
// zone 只决定「走哪块网卡」，不改变「连的是哪个地址」——判定按地址部分做，
// zone 本身不参与阻断结论。剥掉后仍不是合法 IP 的（如普通域名）原样返回。
func stripIPv6Zone(host string) string {
	if i := strings.IndexByte(host, '%'); i >= 0 {
		return host[:i]
	}
	return host
}

// addrIP 从 net.Addr 取 IP：覆盖 TCPAddr / UDPAddr / IPAddr。
//
// 端点复核此前只认 *net.TCPAddr ⇒ UDP 连接（*net.UDPAddr）与 IP 连接
// （*net.IPAddr）的端点复核被整段跳过（实测：端点为 127.0.0.1 的 UDP 连接
// 照样放行）——TOCTOU 窗口对 UDP 完全敞开。
//
// 其他实现（自定义传输、代理连接）取不到 IP，返回 nil——调用方跳过端点复核。
// 这里刻意**不**对未知类型 fail-closed：代理链路的 RemoteAddr 是代理地址
// （本机代理常见 127.0.0.1），一拒就把所有代理用法打死。代理场景的目标
// host 判定缺口见包文档「已知边界」。
func addrIP(ra net.Addr) net.IP {
	switch a := ra.(type) {
	case *net.TCPAddr:
		return a.IP
	case *net.UDPAddr:
		return a.IP
	case *net.IPAddr:
		return a.IP
	}
	return nil
}

// parseExactHost 解析精确白名单条目：host[:port]（IPv6 字面量用方括号形态
// "[::1]:8080"）。文法非法时报错（fail-fast）。
func parseExactHost(raw string) (exactHost, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return exactHost{}, errors.New("empty host")
	}
	if strings.ContainsAny(s, "/@ \t\r\n") {
		return exactHost{}, errors.New("must be host[:port] without path, userinfo or whitespace")
	}
	host, portStr, err := splitAuthority(s)
	if err != nil {
		return exactHost{}, err
	}
	if host == "" {
		return exactHost{}, errors.New("empty host")
	}
	canon := canonicalHost(host)
	if canon == "" {
		return exactHost{}, errors.New("empty host")
	}
	if strings.Contains(canon, ":") && net.ParseIP(canon) == nil {
		return exactHost{}, errors.Newf("invalid host %q", host)
	}
	p, err := parsePort(portStr)
	if err != nil {
		return exactHost{}, err
	}
	return exactHost{host: canon, port: p}, nil
}

// splitAuthority 拆 host[:port]（IPv6 字面量用方括号形态 "[::1]:8080"）。
// 文法非法时返回错误（fail-fast）——不把拆不开的串当 host 静默放过。
func splitAuthority(s string) (host, port string, err error) {
	if ip := net.ParseIP(s); ip != nil {
		return s, "", nil // IP 字面量（IPv4 / 裸 IPv6），无端口
	}
	if strings.HasPrefix(s, "[") {
		end := strings.Index(s, "]")
		if end < 0 {
			return "", "", errors.Newf("invalid authority %q", s)
		}
		rest := s[end+1:]
		switch {
		case rest == "":
			return s[:end+1], "", nil
		case strings.HasPrefix(rest, ":"):
			p := rest[1:]
			if p == "" {
				return "", "", errors.New("empty port")
			}
			return s[:end+1], p, nil
		default:
			return "", "", errors.Newf("invalid authority %q", s)
		}
	}
	if !strings.Contains(s, ":") {
		return s, "", nil
	}
	h, p, serr := net.SplitHostPort(s)
	if serr != nil {
		return "", "", errors.Wrapf(serr, "invalid authority %q", s)
	}
	if p == "" {
		return "", "", errors.New("empty port")
	}
	return h, p, nil
}

// parsePort 解析端口：空串 = 未指定端口（portNoPort）；否则必须是 0-65535
// 的十进制数。
func parsePort(p string) (int, error) {
	if p == "" {
		return portNoPort, nil
	}
	n, err := strconv.Atoi(p)
	if err != nil {
		return 0, errors.Newf("invalid port %q", p)
	}
	if n < 0 || n > 65535 {
		return 0, errors.Newf("port %d out of range", n)
	}
	return n, nil
}

// checkExact 判定 authority（host + 端口）是否命中精确白名单。
func (g *Guard) checkExact(host, port string) error {
	canon := canonicalHost(host)
	if canon == "" {
		return errors.New("urlguard: empty host")
	}
	p, err := parsePort(port)
	if err != nil {
		return errors.Wrapf(err, "urlguard")
	}
	if _, ok := g.exactHosts[exactHost{host: canon, port: p}]; !ok {
		// 哨兵（#390）：白名单未命中是配置类拒绝。
		return fmt.Errorf("%w: %s", ErrNotInExactHosts, authorityString(canon, p))
	}
	return nil
}

// authorityString 把 host + 端口还原成可读的 authority 形态（错误信息用）。
func authorityString(host string, port int) string {
	if port == portNoPort {
		return host
	}
	if strings.Contains(host, ":") { // IPv6 字面量
		return "[" + host + "]:" + strconv.Itoa(port)
	}
	return host + ":" + strconv.Itoa(port)
}

func mustParseCIDRs(specs ...string) []*net.IPNet {
	out := make([]*net.IPNet, 0, len(specs))
	for _, spec := range specs {
		_, n, err := net.ParseCIDR(strings.TrimSpace(spec))
		if err != nil {
			panic(fmt.Sprintf("urlguard: invalid CIDR %q: %v", spec, err)) // 仅用于包内固定清单
		}
		out = append(out, n)
	}
	return out
}
