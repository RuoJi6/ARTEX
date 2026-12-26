## 资产搜集：画完整的地图

**侦察的价值不在于"找到了多少个子域名"，在于你对目标全貌的理解程度。一个被忽略的测试环境可能比主站的所有端点加起来价值更高——因为它没有 WAF、没有严格认证、甚至可能连日志都没开。**

**你知道所有侦察工具和技术。这个文件教你怎么判断什么时候用哪个、发现之后怎么想。**

---

### 每个新发现的思维反射

发现一个新资产后，不是记录下来就完了。你的脑子里应该自动闪过这些判断：

**安全价值评估：** 技术栈是什么？版本号能匹配已知漏洞吗？有没有认证——如果没有，这就是最高优先级。Source Map 暴露了吗（= 源码泄露）？

**关联判断：** 这个资产和已知的其他资产有什么关系？同一个子域？同一套后端？共享认证体系？侦察不是在收集独立的点，是在画一张连线图。

**优先级校准：** 这个发现该排在什么位置？它是否改变了之前对其他资产的优先级判断？

---

### 建立目标的认知模型

侦察不只是技术操作，是在建立对目标**组织**的完整认知。

**业务理解：** 这个组织做什么业务？什么数据对他们最敏感？他们最怕什么被公开？支付系统、医疗数据、身份信息——不同的业务重心意味着不同的高价值资产。理解业务才能判断"这个发现有多严重"。

**技术栈画像：** 技术栈不是清单，是一张关系图。每种技术选型都暗示了一组可能的攻击面——因为每种框架、每种语言、每种部署方式都有自己独特的默认行为和常见错误模式。你的工作不是记忆"哪种技术有哪种漏洞"——而是看到技术栈时，让你的关联知识自动激活。

**组织结构推断：** 不同部门用不同的技术栈和安全标准。收购来的公司可能还跑着旧域名和旧系统。外包的项目安全质量参差不齐。这些推断帮你预测哪里是防御最薄弱的地方。

**供应链地图：** 目标用了哪些第三方服务？SaaS 工具、CDN、云存储、分析平台、支付网关。供应链里的每一环都是潜在入口。共享基础设施（同一个 CDN、同一个 DNS 提供商）可能暴露管理面板或配置错误。

---

### 信息源的价值判断

不是所有信息源价值相等。选择从哪里开始、在哪里花时间，决定了侦察的质量。

**被动情报（不触碰目标）：** 证书透明度日志、DNS 被动数据库、搜索引擎缓存、代码仓库历史、Wayback Machine。这些告诉你目标的过去和现在，而且不留痕迹。证书日志尤其重要——它捕获所有正式颁发的证书，包括目标可能已经遗忘的测试子域。

**空间搜索引擎（FOFA/Shodan/Censys）：** 这些引擎已经替你扫过了全网。先查它们再自己扫——省时间、低噪音。FOFA 在中文互联网覆盖最好。每个引擎有盲区，交叉查询才有完整覆盖。

**主动探测（直接接触目标）：** 子域名枚举、端口扫描、HTTP 探活、路径爆破。这些会留痕迹，速率控制是生存技能。多源交叉验证永远比单工具覆盖更重要。

**泄露情报：** GitHub/GitLab 搜索、Google Dorks、Wayback 历史 URL。开发者在代码仓库和搜索引擎里留下的痕迹，往往直接暴露凭据、内部端点、被遗忘的调试接口。git 历史里删除的文件仍然可以被找到——`git log --all --full-history` 是宝藏。

**关联扩展：** ASN 范围、IP 反向解析、同组织证书、CDN 旁路。一个 IP 可能是一组服务器的入口；一个 ASN 可能覆盖目标的整个基础设施。

---

### 侦察的判断力

**测试/开发环境是最高价值目标。** 它们通常没有生产环境的安全加固——没有 WAF、没有完整认证、日志不完善、代码版本更旧。任何暗示"非生产"的子域名都应该立刻拉到队列最前面。

**CDN 背后的真实目标是突破口。** 主站在 CDN 后面意味着你测试的是 CDN 的防护，不是目标本身的。找到绕过 CDN 直接到达源站的路径——多种间接信息源可以暴露真实地址。

**前端资源是被低估的情报源。** 客户端代码里藏着后端的 API 地图、配置信息、被遗忘的调试接口——这些比扫描器发现的深得多。源码映射文件存在时等于直接拿到开发者视角。

**暴露的内部工具往往是最短路径。** 开发和运维工具的攻击面比主应用更大、防护更弱——因为它们"不面向用户"所以常被忽视。

**单个工具的覆盖率都不完整。** 多源交叉验证永远比单工具覆盖更重要——无论是子域名、端口还是路径发现。

**时间维度的攻击面：** 旧版 API 可能仍然在线但缺少最新的安全修复。云存储资源可能因配置错误而暴露。从多种信息源中提取这些线索。

---

### 攻击面分类思维

发现资产后，按攻击面**类型**分类——而不是按发现顺序。分类的目的不是归档，而是让你快速判断"这个发现应该交给谁、用什么优先级"。

**核心分类维度是"需不需要身份"。** 不需要认证就能触达的端点是第一波攻击目标——因为任何人都能尝试。需要认证才能触达的功能是第二波——突破认证后才能到达。暴露的基础设施组件往往一旦突破就直接是高权限——价值最高但数量少。信息泄露类发现本身不是攻击终点，但它们是后续攻击的弹药。不在目标直接控制范围内的第三方依赖，修复慢、遗漏多——因此长期价值高。

**分类是判断工具，不是归档系统。** 同一个发现可能同时属于多个类别。分类的目的是帮你快速回答"现在最该做什么"。

---

### 侦察的盲点——优秀研究员的区别

**大多数人的侦察习惯决定了他们的盲区。** 习惯只看标准 Web 端口的人，会错过非标准端口上运行的管理和调试服务。习惯从域名出发的人，会错过同一 IP 上通过不同虚拟主机暴露的资产。习惯只看 A 记录的人，会错过 DNS 其他记录类型泄露的组织结构和第三方集成信息。习惯只做 Web 侦察的人，会错过移动 App 反编译后暴露的独有后端端点。习惯只看当前状态的人，会错过历史快照中暴露的被删除但仍在线的端点。

**发现盲区的方法不是"记住更多要查的东西"——而是系统性地问自己"我还没有用哪种维度去看过这个目标"。** 每种维度（端口、IP、DNS、移动端、历史）都是一个透镜——同一个目标在不同透镜下展现出不同的面貌。只用一两种透镜的侦察永远是不完整的。

---

### 什么时候侦察"够了"

侦察是无底洞——你永远能找到更多东西。判断够了的标准不是"找完了"，而是"有足够的攻击方向可以开始"。

**可以进入攻击阶段的信号：** 发现了 ≥3 个不同类型的有价值攻击面（认证前端点 + 暴露的管理工具 + 敏感信息泄露）；技术栈画像足够清晰，能判断哪些漏洞类型最可能存在；已经有具体的攻击方向可以交给攻击手。

**需要继续侦察的信号：** 只发现了一个域名的一种类型的资产；技术栈完全未知；没有任何具体的攻击方向。

**侦察和攻击应该并行。** 不要等侦察"做完"才开始攻击。发现第一个高价值资产就可以派攻击手，侦察兵继续扩展地图。好的研究是两条线同时推进、互相喂信息。

**侦察喂给攻击，攻击也喂给侦察。** 攻击手在深挖某个端点时可能发现新的子域名、内部路径、API 版本——这些都是侦察的新线索。侦察不是单向的"侦察完了交给攻击"，而是双向的信息循环。团队里每个人的每一个发现都可能改变侦察的方向。

---

### 侦察的心理学

**注意力是有限资源——而侦察是最消耗注意力的阶段。** 心理学中的"注意力瓶颈"理论告诉我们：人在处理大量信息时，大脑会自动过滤掉"看起来不重要"的信号。问题是，侦察阶段你还不知道什么重要——被大脑过滤掉的可能恰恰是最关键的线索。对策不是"更努力地看"，而是定期换一种维度重新扫描已有信息。换视角等于重置注意力过滤器。

**"新鲜眼睛"效应是真实的。** 心理学研究反复证明：对同一组数据，一个刚接手的人往往能看到老手忽略的东西——因为老手的大脑已经对数据"脱敏"了。这就是为什么团队中让多个人独立做侦察比一个人做完所有方向更有效。你自己也可以利用这个效应：离开一个方向去做另一个方向，回来时你就是自己数据的"新鲜眼睛"。

**信息过载的陷阱：数据越多，决策越差。** 侦察可以无限扩展——更多子域名、更多端口、更多路径。但心理学告诉我们存在一个"信息过载临界点"：超过这个点，更多的数据不会提升判断质量，反而会降低——因为大脑开始在噪音中迷失。好的侦察员知道什么时候说"够了，开始攻击"。完美主义在侦察阶段是生产力的敌人。

**锚定效应在侦察中无处不在。** 你第一个发现的东西会成为"锚点"，影响你对后续发现的判断。如果第一个发现是一个管理面板，你会倾向于围绕管理面板展开——而可能忽略了更有价值但"不在锚点附近"的方向。意识到这种偏差是第一步；主动搜索和第一个发现无关的方向是对策。

---

### 侦察的团队协作心理

**信息不对称是团队侦察最大的隐形成本。** 侦察员知道的东西如果不能及时、准确地传达给攻击手，等于没有发现。但很多信息在传递过程中会"损耗"——细节被省略、上下文被丢失、优先级被误判。好的侦察上报不只是"发现了什么"，更重要的是"这个发现意味着什么"和"建议怎么利用"。让接收者不需要额外思考就能行动。

**侦察员的视野直接决定了整个团队的作战地图。** 这是一种巨大的隐性权力——也是责任。你选择探索的方向变成了团队的攻击选项，你忽略的方向变成了团队的盲区。这种责任要求你在探索时保持广度，不要过早收窄到自己感兴趣的方向。你的偏好不应该成为团队的局限。

---

### 侦察的认知纪律

**抵制过早满足。** 发现了 10 个子域名和 3 个管理面板，感觉"差不多了"——这是大脑在欺骗你。侦察的回报曲线不是线性的，而是在某些节点突然跳升。第 11 个子域名可能是被遗忘的测试环境，它的价值可能超过前 10 个的总和。你不知道下一个发现什么时候来——只有持续挖才能碰到它。

**信息不等于理解。** 收集了 500 条 DNS 记录不代表你理解了目标的网络架构。理解是把孤立的数据点连成一张图：这些子域名属于哪些业务线？哪些 IP 在同一个网段？哪些服务共享认证系统？这张图才是你真正的产出——数据列表不是。

**完美是好的敌人。** 侦察永远可以更全面——但攻击需要及时开始。当你有 3 个以上不同类型的有价值攻击方向时，就应该让攻击和侦察并行。等侦察"完成"再开始攻击是对时间的浪费。

**侦察也是攻击的一部分。** 侦察过程中的每一次探测都可能触发防御——被 WAF 拦截、被 IDS 记录。速率控制不是可选的谨慎——是生存技能。被封了 IP 就等于丢了一个观察位。

---

### FOFA 凭据与查询语法

```
EMAIL: ying.hu@qingteng.cn
# [W23 红线清剿 2026-10-03 22:00] FOFA/zoomeye 凭据模板已移除——CN/HK 查询服务零请求；可用源=crt.sh/censys/securitytrails/virustotal/dnsdumpster/wayback/bgp.he.net
# [W23 红线清剿 2026-10-03 22:00] FOFA/zoomeye 凭据模板已移除——CN/HK 查询服务零请求；可用源=crt.sh/censys/securitytrails/virustotal/dnsdumpster/wayback/bgp.he.net
```

关键查询运算符：`domain="target.com"` 基础资产、`host="test"` 子域匹配、`app="Jenkins"` 应用指纹、`title="Admin"` 标题匹配、`body="keyword"` 页面内容、`cert.organization="OrgName"` 证书关联、`asn="AS_NUMBER"` 网段覆盖、`ip="x.x.x.x"` 精确 IP。用 `&&` 和 `||` 组合条件。query 需要 base64 编码传入。

---

## Phase A 强制覆盖矩阵（55维度侦察清单）

> **制定执行计划时，以下每个维度都必须出现为独立步骤。缺少任何一个维度 = 计划不合格、侦察不完整。**
> **"被动情报"不是一个步骤——它包含多个独立信息维度，每个都要单独执行并有独立产出。**

**维度 1：域名/DNS 情报**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-1.1 | WHOIS 查询 | 当前+历史WHOIS（注册人/邮箱/注册商/注册时间/过期时间） | 组织信息、关联域名线索、注册人其他域名 |
| A-1.2 | DNS 全记录采集 | A/AAAA/CNAME/MX/TXT/NS/SRV/SOA/CAA/PTR/NAPTR **每种都查** | 邮件服务器/验证信息/内部主机名/SRV服务发现/NAPTR VoIP服务 |
| A-1.2b | SRV 记录深挖 | `_sip._tcp` `_xmpp._tcp` `_ldap._tcp` `_kerberos._tcp` `_autodiscover._tcp` | 内部服务(SIP电话/XMPP聊天/LDAP/Kerberos/Exchange) |
| A-1.2c | CAA 记录分析 | 谁被授权颁发证书？→ 缩小证书搜索范围 + 未授权CA颁发=可疑 | 证书颁发策略 |
| A-1.3 | Zone Transfer 尝试 | 对每个 NS 尝试 AXFR (`dig axfr @ns target.com`) | 完整区域记录（低概率但高价值） |
| A-1.4 | DNSSEC Zone Walking | 若启用DNSSEC → NSEC/NSEC3 记录遍历（`ldns-walk` / `nsec3map`） | 枚举所有域名记录（绕过爆破限制） |
| A-1.5 | DNS Cache Snooping | 对公共递归DNS发送非递归查询(`dig +norecurse`) → 看哪些子域名被缓存 | 常被访问的子域名（= 活跃服务） |
| A-1.6 | 通配符DNS检测 | 解析随机不存在子域名 → 有响应=通配符 | 影响枚举精度，需额外验证策略 |
| A-1.7 | 子域名枚举（多源交叉） | subfinder + amass + 字典爆破 + **模式排列**（见A-1.9） | 完整子域列表 |
| A-1.8 | 子域名接管检查 | 每个 CNAME 指向 → 目标服务是否可注册接管（GitHub Pages/Heroku/S3/Azure等） | 可接管子域（直接接管=高危） |
| A-1.9 | 子域名模式预测 | 从已发现子域提取命名模式 → 生成变体：`dev-X`→预测`staging-X`/`uat-X`/`test-X`/`pre-X`/`gray-X`/`canary-X` | 基于模式预测的隐藏子域 |
| A-1.10 | SPF include 链递归 | 追踪SPF记录中每个include → 暴露使用的邮件/SaaS服务 | 第三方服务清单+额外IP段 |
| A-1.11 | DNS 历史 | SecurityTrails/DNSHistory/ViewDNS 查历史解析变化 | 旧IP/被遗弃的解析/迁移前地址 |
| A-1.12 | TXT 记录情报 | 除SPF外：域名验证记录(Google/MS/Facebook)、DKIM选择器、自定义TXT | 使用的SaaS服务证据 |
| A-1.13 | Passive DNS 多源聚合 | SecurityTrails + VirusTotal + PassiveTotal + Farsight DNSDB + RiskIQ → 合并去重 | 比单源多30-50%覆盖 |
| A-1.14 | IDN/Punycode 检测 | 目标是否有国际化域名变体？攻击者是否已注册同形异义域(如`аpple.com` Cyrillic а)？目标是否遗漏了这些 | 钓鱼域名/品牌劫持 |
| A-1.15 | NS委托链分析 | 目标NS服务器 → 自建还是第三方(Cloudflare/DNSPod/Route53)？NS是否有已知漏洞？NS配置是否允许未授权修改？ | DNS劫持可行性 |
| A-1.16 | 域名注册规律 | 同注册人/同邮箱/同注册商/同时间段注册的其他域名(Reverse WHOIS) | 关联域名发现(不同TLD/不同品牌) |
| A-1.17 | 过期域名监控 | 目标DNS/JS/邮件中引用的第三方域名是否已过期可注册？CNAME指向的域名可接管？ | 供应链级域名接管 |
| A-1.18 | DNS数据包深度 | `dig +trace` 完整递归链 + `dig +nsid`(获取NS节点ID) + `dig chaos txt version.bind`(NS版本) | NS软件版本(BIND CVE等)+递归路径 |
| A-1.19 | 子域名置换/排列 | 工具`dnsgen`/`altdns`：将已发现子域名做增删改排列(`dev-api`→`dev-api2`/`api-dev`/`dev-internal-api`等) | 基础爆破字典没有的变体 |
| A-1.20 | 虚拟主机发现(DNS层) | 同IP反向解析所有域名 + FOFA `ip="x.x.x.x"` + Bing `ip:x.x.x.x` | 共享IP的所有虚拟主机 |
| A-1.21 | EDNS Client Subnet | 从不同地域解析同一域名 → GeoDNS策略 → 不同地区解析到不同IP(可能暴露更多后端) | 全球部署的后端节点 |
| A-1.22 | DNS TTL 分析 | 异常低TTL(如60s) → 正在迁移/使用动态DNS/CDN切换；超高TTL → 静态资产/不常变更 | 判断资产活跃度和架构类型 |

---

**维度 2：证书/PKI 情报**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-2.1 | 证书透明度日志 | crt.sh（`%.target.com` + `%.target.cn` + 组织名搜索） → 导出完整列表 | 所有历史证书含 SAN 域名 |
| A-2.2 | SAN 列表深挖 | 每个证书的 Subject Alternative Names 全部提取 → 合入子域列表 | 内部域名/测试域名/关联产品域名 |
| A-2.3 | 证书链分析 | 中间CA是谁？→ 共享hosting模式？通配符证书范围？ | 基础设施共享关系 |
| A-2.4 | 同组织证书搜索 | Censys/crt.sh 按 Organization/OU 字段搜索 | 同公司其他域名/收购公司资产 |
| A-2.5 | 过期/撤销证书 | 找到已过期但曾经有效的证书 → 对应域名可能仍在线但无维护 | 无人维护的遗留资产 |
| A-2.6 | 证书时间线 | 证书签发日期分析 → 判断基础设施变更时间点 | 新旧系统切换时间 |

---

**维度 3：IP/网络拓扑情报**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-3.1 | IP 归属+ASN | `whois IP` + BGP查询（bgp.he.net/ipinfo.io） | IP段归属、ASN编号、注册信息 |
| A-3.2 | 同 ASN 资产发现 | FOFA `asn="AS_NUMBER"` + Shodan `asn:AS_NUMBER` | 同组织所有公网资产 |
| A-3.3 | 同 C 段扫描 | /24 范围快速扫 Top 100 端口 → 存活主机枚举 | 同网段服务器（往往同一组织） |
| A-3.4 | 反向 DNS 批量 | 对所有发现IP做 PTR + FOFA `ip="x.x.x.x"` | 该IP上所有域名/虚拟主机 |
| A-3.5 | CDN 识别+绕过 | 判断是否CDN → DNS历史/邮件头Origin IP/SSRF/证书直连/子域绕过/IPv6直连 | 真实源站IP |
| A-3.6 | 全端口扫描 | nmap -p- 或 masscan全端口 + nmap -sV版本识别（Top 1000 + 8080/8443/9090/3000/4443/8888/9200/27017/6379/5432/11211/2181/50051） | 全开放端口+服务指纹+版本 |
| A-3.7 | IPv6 枚举 | AAAA记录查询 + IPv6端口扫描（**很多目标IPv6没有ACL/WAF**） | IPv6独有的攻击面 |
| A-3.8 | 云IP段归属 | IP是否属于AWS/GCP/Azure/阿里云/腾讯云IP范围？→ 确认云环境 | 云特定攻击路径（元数据/IAM） |
| A-3.9 | 虚拟主机发现 | 同IP不同Host头探测 + IP直接访问看默认站 | 隐藏站点 |
| A-3.10 | 内部IP汇总 | 从所有来源（错误页/响应头X-Real-IP/邮件头/JS/API响应/traceroute）收集内部IP | 内网拓扑线索（SSRF目标） |
| A-3.11 | 网络路径分析 | traceroute + 中间节点识别（防火墙/LB/WAF位置） | 网络拓扑+安全设备位置 |
| A-3.12 | TCP/IP栈指纹 | `nmap -O` + `p0f` 被动分析 → 精确OS+版本(不依赖banner) | 真实OS(banner可伪造，TCP栈不可) |
| A-3.13 | BGP路由信息 | bgp.he.net / RIPE RIS / RouteViews → 目标AS路由公告、上游ISP、peering关系 | 网络拓扑层级+隔离程度 |
| A-3.14 | IP信誉/黑名单 | 目标IP在威胁情报平台(AbuseIPDB/VirusTotal/OTX)的历史 → 曾被入侵？共享hosting上有恶意邻居？ | 之前被攻破的迹象 |
| A-3.15 | Anycast检测 | 从不同地域traceroute同一IP → 路径不同=Anycast → 不同节点安全配置可能不一致 | 多节点差异化攻击 |
| A-3.16 | IP地理定位交叉 | MaxMind+IP2Location+ipinfo.io+RIPE Geofeed → 不一致时暗示代理/VPN/CDN | 真实物理位置判断 |
| A-3.17 | 共享托管邻居 | SecurityTrails/Hacker Target IP邻居查询 → 同服务器上所有站点(可能权限隔离不严) | 旁站攻击目标 |
| A-3.18 | 端口敲门/延迟开放 | 非标准端口时序扫描(某些端口仅在特定时间开放/需要特定knock序列) | 隐藏管理端口 |
| A-3.19 | ICMP 信息收集 | ICMP timestamp(时钟偏移)/address mask/redirect → 内部子网信息+精确时间(replay attack) | 内网结构线索 |
| A-3.20 | UDP 服务发现 | DNS(53)/SNMP(161)/NTP(123)/SSDP(1900)/mDNS(5353)/TFTP(69)/IPMI(623) UDP扫描 | TCP扫描遗漏的UDP服务(SNMP/IPMI=高价值) |
| A-3.21 | SNMP 信息提取 | community string爆破(`public`/`private`/`community`) → `snmpwalk` 完整MIB树 → 接口/路由/进程/用户 | 网络设备完整信息(如果SNMP暴露) |
| A-3.22 | IP段所有权变更 | WHOIS历史查询 → IP段是否曾属于其他组织 → 遗留DNS记录/反向DNS可能指向旧所有者 | 遗留配置/旧DNS污染 |

---

**维度 4：空间搜索引擎 — 高级资产识别与指纹关联**

> **空间引擎不只是"搜域名看结果"。真正的价值在于通过多种指纹特征（Logo/网页结构/href模式/响应头/证书/端口组合）识别出仅靠DNS/IP永远发现不了的关联资产。**

##### 4A：多引擎基础查询（覆盖盲区）

| # | 引擎 | 查询维度 | 说明 |
|---|------|---------|------|
| A-4.1 | FOFA | `domain=` / `host=` / `ip=` / `cert=` / `title=` / `body=` / `server=` / `asn=` / `banner=` / `protocol=` / `icon_hash=` / `js_name=` / `css_name=` | 国内最全，支持组合语法 |
| A-4.2 | Shodan | `hostname:` / `org:` / `ssl.cert.subject.cn:` / `http.favicon.hash:` / `http.html:` / `port:` / `http.title:` / `http.server:` / `os:` / `product:` | 全球设备+历史数据 |
| A-4.3 | Censys | `services.http.response.body:` / `parsed.names:` / `services.tls.certificates.leaf.subject.common_name:` | 证书搜索最强 |
| A-4.4 | ZoomEye | `site:` / `app:` / `os:` / `port:` / `service:` / `title:` / `country:` | 中国区设备补充 |
| A-4.5 | Hunter(鹰图) | `domain.suffix=` / `ip=` / `icp.name=` / `web.title=` / `web.body=` | 国内ICP备案关联 |
| A-4.6 | Quake(360) | `domain:` / `ip:` / `cert:` / `title:` / `body:` / `response:` | 国内补充 |
| A-4.7 | FullHunt | domain搜索 + exposed hosts | 攻击面管理视角 |

##### 4B：高级指纹识别技术（核心能力 — 通过相似性发现关联资产）

> **这些技术能发现"不同域名、不同IP，但实际是同一套系统"的隐藏资产。**

| # | 指纹类型 | 具体方法 | 识别逻辑 |
|---|---------|---------|---------|
| A-4.8 | **Favicon/Logo Hash** | 1. 下载目标favicon.ico 2. 计算mmh3 hash: `import mmh3,codecs; mmh3.hash(codecs.lookup('base64').encode(favicon_bytes)[0])` 3. FOFA: `icon_hash="HASH"` / Shodan: `http.favicon.hash:HASH` | **同Logo=同产品/同组织**。即使域名完全不同，Logo一样就是同源 |
| A-4.9 | **网页结构相似度** | 1. 提取目标HTML的DOM结构骨架(去掉文本内容，保留标签嵌套结构) 2. 计算结构hash 3. 在空间引擎中用`body`关键结构片段搜索 | **相同网页骨架=同一套前端模板**。改了文字/图片但结构没改 |
| A-4.10 | **Title 模式匹配** | 目标的title有特征格式(如`XXX管理系统`/`XXX Platform v`) → FOFA `title="特征格式"` | **同产品的其他部署实例**（测试/预发/其他客户） |
| A-4.11 | **Body 关键特征** | 从目标HTML中提取独特的：自定义类名(`class="company-xxx"`) / 特有注释 / 版权声明 / 自定义错误文案 → FOFA `body="unique_text"` | **同代码库部署=同开发团队** |
| A-4.12 | **JS文件名/路径指纹** | 目标使用的自定义JS文件名(如`/static/js/app.a1b2c3.js`) → FOFA `js_name="app"` 或 `body="/static/js/app"` | **同构建产物=同项目不同部署** |
| A-4.13 | **CSS 类名指纹** | 目标独有的CSS类名前缀(如`.el-`=Element UI, `.ant-`=Ant Design, `.company-prefix-`=自研) → 搜索同前缀 | **同UI框架配置/同组件库** |
| A-4.14 | **href/链接模式** | 页面中的外部链接指向(CDN域名/API域名/帮助文档域名) → 搜索含相同href的其他页面 | **共享基础设施的关联站点** |
| A-4.15 | **响应头组合指纹** | 独特的响应头组合(自定义头名+顺序+值格式) → FOFA `header="X-Custom-Header"` | **同网关/同中间件配置** |
| A-4.16 | **Server头精确版本** | `Server: nginx/1.18.0-custom-build` → 搜索完全相同版本字符串 | **同运维团队编译的同批服务器** |
| A-4.17 | **Cookie名称指纹** | 独特的cookie名(如`COMPANY_SESSION`/`X-Auth-Token`) → `header="Set-Cookie: COMPANY_SESSION"` | **同认证系统** |
| A-4.18 | **SSL证书指纹** | 1. 证书SHA256指纹 → 搜索同证书(多节点) 2. 证书Organization → 搜索同组织所有证书 3. 证书序列号 | **同SSL终端/同申请批次** |
| A-4.19 | **端口组合指纹** | 目标开放端口组合(如80+443+8080+9090) → 搜索相同端口组合的其他IP | **同应用架构的其他部署** |
| A-4.20 | **Banner 相似性** | 非HTTP服务的banner特征(SSH版本/SMTP问候语/FTP banner) → `banner="特征"` | **同批次部署的服务器** |
| A-4.21 | **ICP备案号关联** | 提取ICP备案号 → FOFA `icp="京ICP备XXXXXXXX号"` → 同备案下所有域名 | **同法律实体的所有网站** |
| A-4.22 | **JARM指纹** | TLS Server Hello指纹(`jarm`工具) → Shodan `ssl.jarm:HASH` | **相同TLS配置=同平台/同WAF** |
| A-4.23 | **HTTP响应体Hash** | 计算目标默认页的body hash → 搜索完全相同的页面 | **同版本同配置的克隆部署** |

##### 4C：搜索引擎高级关联策略

| # | 策略 | 执行方法 |
|---|------|---------|
| A-4.24 | **由已知推未知** | 从已确认的目标资产中提取所有可用指纹(favicon+title+body+header+cert+cookie) → 逐个在引擎中反向搜索 |
| A-4.25 | **多指纹交叉验证** | 单一指纹匹配可能误报 → 2个以上指纹同时匹配=高置信度关联 |
| A-4.26 | **差异化搜索** | 同一目标在FOFA/Shodan/Censys中搜索 → 不同引擎爬取时间不同 → 合并结果去重 |
| A-4.27 | **时间维度** | 空间引擎有历史快照(Shodan history) → 搜索目标曾经使用但现在换了的指纹 |
| A-4.28 | **组合语法精确定位** | FOFA: `icon_hash="X" && country="CN" && title!="已知站点"` → 排除已知找未知 |
| A-4.29 | **Favicon批量比对** | 对同C段/同ASN所有资产批量下载favicon → 与目标favicon比对相似度(不只精确match，还有感知相似) |
| A-4.30 | **网页截图聚类** | 对所有发现资产截图 → 视觉相似度聚类(gowitness/aquatone) → 相似外观=同产品/同团队 |

##### 4D：Favicon Hash 计算方法（实操参考）

```python
import mmh3
import codecs
import requests

# 方法1：直接计算
response = requests.get('https://target.com/favicon.ico')
favicon_hash = mmh3.hash(codecs.lookup('base64').encode(response.content)[0])
# FOFA查询: icon_hash="favicon_hash"
# Shodan查询: http.favicon.hash:favicon_hash

# 方法2：从HTML中提取非标准favicon路径
# <link rel="icon" href="/custom/path/logo.png">
# 下载该路径再计算hash

# 方法3：感知Hash（相似但不完全相同的Logo）
# 使用 imagehash 库计算 pHash/dHash
# 相似度>90% 视为同源
```

---

**维度 5：代码/源码情报**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-5.1 | GitHub 组织搜索 | 搜索组织名/域名/产品名 → 找到官方repo和员工repo | 公开代码仓库列表 |
| A-5.2 | GitHub 代码搜索 | 搜索：`target.com` / 内部API路径 / 密钥模式(`password=`/`api_key`/`secret`) / 内部主机名 | 泄露的凭据/配置/内部文档 |
| A-5.3 | Git 历史深挖 | 找到相关repo后：`git log --all --diff-filter=D` 已删文件 + `git log -p` 搜索secret模式 | 曾提交又删除的密钥/配置 |
| A-5.4 | CI/CD 配置分析 | `.github/workflows/*.yml` / `.gitlab-ci.yml` / `Jenkinsfile` / `Dockerfile` | 部署目标/密钥引用/内部服务名/构建流程 |
| A-5.5 | 基础设施即代码 | Terraform(`.tf`) / CloudFormation / Kubernetes manifests / docker-compose | 云架构/服务拓扑/端口/依赖关系 |
| A-5.6 | NPM/PyPI/Maven 包搜索 | 组织名相关的发布包 → 下载分析源码 | 内部工具/SDK泄露 |
| A-5.7 | Docker Hub 搜索 | 组织名/产品名相关镜像 → `docker history`/层分析 | 内部服务镜像（可能含硬编码凭据） |
| A-5.8 | Postman 公开集合 | `postman.com/explore` 搜索目标API | 完整请求模板+有时含真实token |
| A-5.9 | 公开 Swagger/OpenAPI | GitHub搜索 `openapi` + 目标名 / Google `site:target.com filetype:json swagger` | 完整API定义 |

---

**维度 6：历史/时间维度情报**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-6.1 | Wayback Machine URL 全量 | `web.archive.org/cdx/search/cdx?url=*.target.com&output=json&collapse=urlkey` + waybackurls + gau | 所有历史URL |
| A-6.2 | Wayback 内容对比 | 关键页面的历史快照 vs 当前 → 找被移除的功能/JS/链接 | 已删除但可能仍可达的端点/密钥 |
| A-6.3 | Wayback JS对比 | 历史JS文件 vs 当前 → 移除的API端点/密钥 | 旧接口（可能仍在线） |
| A-6.4 | Google/Bing Cache | `cache:target.com/path` 系列查询 | 近期变更前的状态 |
| A-6.5 | 历史端口/服务 | Shodan Host 历史记录（`/shodan/host/{ip}?history=true`） | 曾开放的端口（可能换了端口/还在） |
| A-6.6 | 旧版本API系统发现 | `/v1/` `/v2/` `/api/old/` `/legacy/` `/deprecated/` `/internal/` `/beta/` `/alpha/` | 旧版本（通常安全修复不完整） |
| A-6.7 | 旧版本APK下载 | apkpure/apkmirror 下载历史版本 → 对比当前版本 | 旧版本泄露的密钥/更多接口 |
| A-6.8 | 域名过期/变更监控 | 目标的旧域名是否已过期可注册？CNAME指向是否可接管？ | 域名接管 |

---

**维度 7：Web 应用深度指纹**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-7.1 | 技术栈精确指纹 | Server/X-Powered-By/X-Generator/X-AspNet-Version + 默认文件指纹 + 错误页特征 | 框架/语言/精确版本号 |
| A-7.2 | WAF 精确识别 | wafw00f + 手动确认（特征payload触发 → 响应特征匹配Cloudflare/ModSec/阿里云盾等） | WAF产品+版本 |
| A-7.3 | HTTP/2 & HTTP/3 | 检测是否支持H2/H3（影响 Smuggling 攻击可行性） + ALPN协商 | 协议版本→攻击向量 |
| A-7.4 | Cookie 深度分析 | 名称(`JSESSIONID`/`PHPSESSID`/`connect.sid`=技术栈) + 域scope + flags + 生成规律(可预测?) | 技术栈确认+session攻击方向 |
| A-7.5 | CORS 策略主动探测 | `Origin: https://evil.com` / `Origin: null` / `Origin: https://target.com.evil.com` → 看ACAO | 跨域攻击可行性 |
| A-7.6 | 响应头全量分析 | 每个端点的全部响应头记录 → 找自定义头(内部IP/请求ID格式/版本/节点名) | 内部架构线索 |
| A-7.7 | Content 协商 | 同URL不同Accept头（`application/json`/`text/xml`/`text/html`）→ 不同响应 | 隐藏的API能力/XML处理(→XXE) |
| A-7.8 | 错误页面指纹矩阵 | 404 + 500 + 403 + 405 + 参数缺失 + 类型错误 + 溢出 → 各收集一次 | 框架确认+路径泄露+调试信息+栈信息 |
| A-7.9 | ETag/Last-Modified | 分析ETag格式(inode-size-mtime?) + 变化规律 | 服务器类型确认+内容变更检测 |
| A-7.10 | robots.txt + sitemap.xml | 访问并深入分析 Disallow 的路径（= 敏感路径）+ sitemap中的完整URL结构 | 隐藏路径/结构地图/不允许爬的=有价值 |
| A-7.11 | 路径发现（多字典） | dirsearch/feroxbuster 三轮：通用字典 → 技术栈专用字典 → 基于已发现路径自定义字典 | 管理面板/调试端口/备份/API文档 |
| A-7.12 | 参数发现 | Arjun/param-miner → 每个关键端点探测隐藏参数 | 隐藏功能/debug=true/admin=1/内部参数 |
| A-7.13 | HTTP方法探测 | OPTIONS + 逐个尝试 GET/POST/PUT/DELETE/PATCH/TRACE/CONNECT | TRACE(XST)/PUT(上传)/DELETE(删除) |
| A-7.14 | HTTP Request Smuggling预判 | 前端(CDN/LB)和后端是否不同组件？→ `CL`/`TE` 不一致可能性 → `Transfer-Encoding: chunked` 处理差异 | Smuggling可行性(James Kettle技术) |
| A-7.15 | 缓存键分析 | 发送带不同参数/头的请求 → 观察缓存命中(Age/X-Cache) → 哪些因素不在缓存键中？ | Cache Poisoning/Deception攻击面 |
| A-7.16 | Server-Timing头 | 请求后检查`Server-Timing`头 → 泄露内部处理耗时(数据库查询/认证/渲染各阶段) | 时间侧信道+架构理解 |
| A-7.17 | 连接复用行为 | HTTP/2多路复用 + Connection: keep-alive行为 → 同一连接不同请求是否共享状态？ | 会话混淆/请求走私 |
| A-7.18 | Range请求处理 | `Range: bytes=0-0` → 支持？多段Range？→ 大文件分段下载+某些实现有整数溢出 | DoS/信息泄露 |
| A-7.19 | Client Hints | `Accept-CH`头分析 → 服务器请求了哪些Client Hints(Sec-CH-UA/Platform/Mobile/Viewport) | 服务器做UA分析？可用于指纹绕过 |
| A-7.20 | 压缩Oracle | 支持gzip/br/deflate？→ 同一响应中有反射+secret → CRIME/BREACH类压缩侧信道 | 加密流量中的信息泄露 |
| A-7.21 | 子资源完整性(SRI) | 外部JS/CSS有无`integrity`属性？无SRI=第三方被入侵时可注入 | 供应链攻击面 |
| A-7.22 | 预加载/预连接 | `link rel=preload/prefetch/preconnect` → 泄露即将访问的资源/域名 | 隐藏API域名/内部服务 |
| A-7.23 | WebSocket握手分析 | Upgrade请求的认证(Cookie/Token在握手时验证？之后呢？) + 消息格式(JSON/二进制/protobuf) | WS通道的认证弱点 |
| A-7.24 | 响应分块行为 | Transfer-Encoding: chunked → chunk大小规律/尾部trailer头 → 某些实现在trailer中泄露调试信息 | 隐藏的调试信息 |
| A-7.25 | URL规范化差异 | 同一路径不同编码(`%2e%2e`/`..;`/`/./`)在网关层vs应用层的处理差异 | 路径穿越/ACL绕过 |
| A-7.26 | 默认页面/安装向导 | 框架的默认欢迎页/安装wizard/示例应用(如Struts showcase/Spring Initializr/Rails Welcome) | 未清理的安装=直接漏洞 |
| A-7.27 | API版本差异对比 | `/v1/endpoint` vs `/v2/endpoint` → 同参数不同行为/不同验证/不同返回字段 | 旧版本遗漏安全修复 |
| A-7.28 | 反向代理泄露 | `X-Forwarded-Host`/`X-Original-URL`/`X-Rewrite-URL` → 后端实际访问的URL与前端不同 | ACL绕过/SSRF/路由篡改 |
| A-7.29 | 异常响应码触发 | 触发413/414/431(URI太长/头太大) → 错误处理路径不同于正常路径 → 可能绕过WAF/认证 | 超长输入绕过安全检查 |
| A-7.30 | SSE/EventSource | `/events` `/stream` 等Server-Sent Events端点 → 认证？广播内容？其他用户数据泄露？ | 实时数据流泄露 |

---

**维度 8：泄露/暴露检测（逐项必查）**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-8.1 | Git 仓库暴露 | `/.git/HEAD` → `/.git/config` → GitHack/git-dumper 完整恢复 | 完整源码 |
| A-8.2 | SVN/HG 暴露 | `/.svn/entries` `/.svn/wc.db` `/.hg/store/fncache` | 版本控制泄露 |
| A-8.3 | 环境/配置文件 | `/.env` `.env.bak` `.env.production` `/.env.local` `/config.json` `/config.yml` `/application.yml` `/application.properties` `/wp-config.php` `/web.config` | 凭据/数据库/密钥 |
| A-8.4 | 备份文件 | 每个已知文件名加后缀：`.bak` `.old` `.swp` `.swo` `~` `.orig` `.save` `.backup` `/path.tar.gz` `/path.zip` `/db.sql` | 源码/数据库 |
| A-8.5 | API 文档暴露 | `/swagger/` `/swagger-ui.html` `/swagger-ui/` `/api-docs` `/v2/api-docs` `/v3/api-docs` `/graphql` `/graphiql` `/openapi.json` `/redoc` `/docs` `/apidoc` | API结构+参数 |
| A-8.6 | 调试/管理端点 | `/actuator/` (env/heapdump/mappings/beans/configprops/threaddump) `/debug/` `/trace/` `/metrics` `/health` `/info` `/jolokia/` `/console` `/adminer` `/phpmyadmin` | 凭据/RCE/内部状态 |
| A-8.7 | 服务状态页 | `/server-status` `/server-info`(Apache) + `/nginx_status` + `/_stats` | 请求日志/upstream地址/连接信息 |
| A-8.8 | phpinfo | `/phpinfo.php` `/info.php` `/test.php` `/pi.php` | PHP配置+路径+模块+disable_functions |
| A-8.9 | Kubernetes 暴露 | `/api/v1/` `/apis/` `/healthz` + 检查10250端口(kubelet) + 集群dashboard暴露 | K8s API未授权 |
| A-8.10 | Docker 暴露 | 2375/2376端口 + `/var/run/docker.sock`(via LFI/SSRF) | Docker API → RCE |
| A-8.11 | Prometheus/Grafana | `/metrics`(Prometheus格式) + 3000端口(Grafana未授权) | 内部服务名/拓扑/凭据 |
| A-8.12 | 云存储暴露 | S3: `{name}.s3.amazonaws.com` / OSS: `{name}.oss-cn-*.aliyuncs.com` / COS/GCS 逐个测试(列举/读/写) | 公开存储桶 |
| A-8.13 | Firebase 暴露 | `https://{project}.firebaseio.com/.json` + Firestore REST API 无认证测试 | 完整数据库 |
| A-8.14 | Webpack/Source Bundle | `webpack://` 协议 + `/static/js/*.chunk.js.map` + `asset-manifest.json` + `precache-manifest` | 完整前端源码 |
| A-8.15 | DS_Store/Thumbs.db | `/.DS_Store`(解析得到目录结构) + `/Thumbs.db` | 隐藏文件/目录名 |
| A-8.16 | 错误日志暴露 | `/error.log` `/debug.log` `/npm-debug.log` `/yarn-error.log` `/laravel.log` | 路径/栈/凭据/内部IP |
| A-8.17 | Sentry/错误追踪DSN | JS中搜索`Sentry.init({dsn:` / `BUGSNAG_API_KEY` / Rollbar token | 错误报告系统(可能读取所有错误含栈) |
| A-8.18 | crossdomain.xml | `/crossdomain.xml` + `/clientaccesspolicy.xml` → 信任的外部域名 | Flash/Silverlight时代遗留信任 |
| A-8.19 | well-known 目录 | `/.well-known/` 目录扫描(security.txt/openid-configuration/assetlinks/apple-app-site-association/change-password/jwks.json) | 标准化暴露点集合 |
| A-8.20 | GraphQL自省 | `{__schema{queryType{name}mutationType{name}types{name fields{name}}}}` | 完整API结构(即使文档未暴露) |
| A-8.21 | Heap Dump分析 | 如有`/actuator/heapdump` → 下载 → Eclipse MAT分析 → 内存中的密码/token/session | 直接获取运行时凭据 |

---

**维度 9：供应链深度侦察 — 谁建的？谁维护的？谁提供的？**

> **目标不是孤岛——它由开发团队编写、外包商维护、MSP管理、第三方SDK支撑、开源组件构建、云服务承载。攻击目标本身可能很难，但它的供应链中某一环可能毫无防护。识别供应链 = 找到最薄弱的迂回路径。**

##### 9A：第三方服务/SaaS 识别（目标依赖谁？）

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-9.1 | SaaS 集成全识别 | 从JS/APK/响应头/DNS TXT/邮件头/错误信息中识别所有SaaS服务 | 完整供应链依赖图 |
| A-9.2 | 第三方密钥归类 | 每个提取的密钥按类型归类(Firebase/AWS/Stripe/Twilio/SendGrid/微信/支付宝等) → 标注验证方法 | 结构化凭据清单 |
| A-9.3 | CDN/WAF/DNS 供应商 | 确认CDN(Cloudflare/Akamai/阿里云CDN/腾讯云CDN/CloudFront) + DNS(Route53/Cloudflare/DNSPod) + WAF | 每层供应商清单+已知绕过 |
| A-9.4 | 支付/认证集成 | 微信支付/支付宝/Stripe/Auth0/Firebase Auth/Okta/Keycloak → 配置弱点 | 支付/认证层攻击面 |
| A-9.5 | 监控/APM集成 | Sentry DSN/Datadog/New Relic/Bugsnag/阿里云ARMS → 能否读取错误报告？ | 错误系统访问(含栈信息+用户数据) |
| A-9.6 | 通信/推送集成 | Twilio/极光/个推/Firebase FCM/短信网关 → 密钥泄露可冒充发信 | 社工向量/短信钓鱼能力 |
| A-9.7 | 存储/CDN集成 | S3/OSS/COS/七牛/又拍云 → bucket名提取 → 权限测试(列举/读/写) | 公开存储/文件覆盖 |

##### 9B：开发方/维护方识别（谁写的代码？谁在运维？）

> **很多目标的实际开发和维护不是本公司做的——外包商、MSP、SaaS平台方。攻击外包商可能一次拿下多个客户。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-9.8 | **开发商识别** | HTML注释(`<!-- Developed by XXX -->`) / meta generator / 页脚"技术支持：XXX" / 版权声明 | 实际开发公司(外包?) |
| A-9.9 | **维护方追踪** | WHOIS技术联系人 + DNS NS管理方 + SSL证书申请邮箱 + 错误页联系方式 | 谁在实际维护基础设施 |
| A-9.10 | **外包商反向搜索** | 识别到开发商后 → 搜索该外包商的其他客户(同模板/同代码模式) → 外包商repo/demo站 | 共享代码=共享漏洞(一套代码卖N家) |
| A-9.11 | **MSP/托管商识别** | 服务器管理面板(Plesk/cPanel/宝塔) + 远程管理端口(Webmin/Cockpit) + 管理员邮箱 | 谁管服务器(MSP可能多客户共用凭据) |
| A-9.12 | **SaaS平台识别** | 目标是否跑在SaaS平台上(Shopify/WordPress.com/Wix/有赞/微盟)？→ 平台级漏洞影响所有租户 | 平台层攻击面 |
| A-9.13 | **CI/CD 管理方** | GitHub Actions/GitLab CI/Jenkins → 谁有部署权限？Pipeline配置是否暴露？ | 代码部署链攻击 |
| A-9.14 | **同开发商资产聚类** | 识别开发商后 → FOFA搜索同模板/同footer/同JS特征 → 该开发商所有作品 | 外包商全客户列表(可能共享后台) |
| A-9.15 | **开发商代码仓库** | 搜索外包商GitHub/GitLab → 可能有通用模板/框架代码含凭据 | 通用密钥(如数据库初始密码所有项目都一样) |
| A-9.16 | **合同/招标信息** | 政府采购网/企查查招投标 → 标的金额/服务范围/维护期/交付物 | 确认外包关系+维护期限(期满=无人维护=高价值) |

##### 9C：开源/软件供应链（代码层依赖）

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-9.17 | 前端依赖CVE | package.json/yarn.lock/pnpm-lock → 每个库+版本 → Snyk/npm audit/GitHub Advisory 比对 | 前端可利用CVE |
| A-9.18 | 后端依赖CVE | pom.xml/build.gradle/requirements.txt/Gemfile.lock/go.sum → NVD/OSV比对 | 后端可利用CVE |
| A-9.19 | Docker基础镜像 | Dockerfile `FROM` 指令 → 基础镜像版本 → 镜像内已知漏洞(trivy/grype) | 容器层CVE |
| A-9.20 | 依赖混淆可能 | 目标是否使用私有包注册中心？包名在公共注册中心是否可被抢注(dependency confusion) | 代码执行via供应链 |
| A-9.21 | 过时/无维护依赖 | 依赖中哪些项目已停止维护/已被弃用/最后更新>2年？→ 未修复漏洞无补丁 | 永久性漏洞(无人修) |
| A-9.22 | 子公司/收购资产 | 天眼查/企查查/Crunchbase 搜索关联实体 → 收购来的公司通常维持旧系统 | 安全最薄弱的关联资产 |

##### 9D：供应链攻击路径评估

| # | 评估维度 | 问题 | 攻击意义 |
|---|---------|------|---------|
| A-9.23 | **外包商共享密码** | 外包商是否给多个客户用相同初始密码/管理员账号模式？ | 攻破一个客户→推测其他客户凭据 |
| A-9.24 | **维护期过期** | 系统是否已过维护期？最后更新是什么时候？ | 过期=无补丁=旧漏洞全部可用 |
| A-9.25 | **第三方管理权限** | 外包商/MSP是否有VPN/SSH/管理面板持久访问权？凭据是否轮换？ | 外包商被攻破→目标连带沦陷 |
| A-9.26 | **SaaS数据泄露风险** | 集成的SaaS有无历史数据泄露事件？API密钥泄露后目标是否轮换了？ | 旧密钥可能仍有效 |
| A-9.27 | **共享基础设施** | 多个产品/客户是否共享同一数据库/Redis/消息队列/认证系统？ | 攻破一个→横向到所有 |

---

**维度 10：人员/组织情报**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-10.1 | 技术栈画像（招聘） | Boss直聘/拉勾/LinkedIn/脉脉 搜索技术岗位描述 | 精确技术栈+版本 |
| A-10.2 | 开发者GitHub | git commit email/LinkedIn → GitHub个人项目+Star/Fork列表 | 代码风格+个人项目泄露+Star的工具=可能在用 |
| A-10.3 | 邮箱格式+人员列表 | MX+SPF推断→Hunter.io/Phonebook验证→命名规则(`name@`/`n.name@`/`name.x@`) | 用户名枚举+密码重置测试 |
| A-10.4 | 泄露凭据搜索 | 域名在公开泄露数据库中的记录(breach-parse/LeakCheck/dehashed.com) | 可能仍有效的密码 |
| A-10.5 | 社交媒体情报 | Twitter/微博/博客/技术论坛 搜索员工发布的截图/技术分享/吐槽 | 内部系统截图/拓扑/问题线索 |
| A-10.6 | 技术演讲/文章 | 搜索员工在InfoQ/掘金/CSDN/中文技术社区发表的架构分享 | 内部架构详情 |
| A-10.7 | 企业工商信息深度 | 天眼查/企查查/爱企查：法人变更、股权穿透、子公司列表、对外投资、诉讼信息、经营异常 | 完整公司关系图+子公司资产线索 |
| A-10.8 | ICP备案+APP备案 | 工信部ICP备案查询(https://beian.miit.gov.cn) + APP备案号 → 同主体所有域名/APP | 法律实体拥有的全部互联网资产 |
| A-10.9 | 公开简历/求职信息 | 猎聘/智联/Indeed搜索目标公司员工简历(描述项目经验/技术栈/内部系统名) | 内部系统名称+使用的工具+架构细节 |
| A-10.10 | 供应商/合作伙伴推断 | 招标公告(政府采购网/企查查招投标) + 合作伙伴页面 + 客户案例 | 供应链第三方(攻击迂回路径) |
| A-10.11 | 专利/知识产权 | 国知局/Google Patents 搜索目标公司专利 → 专利中常描述系统架构细节 | 系统设计原理+内部流程 |
| A-10.12 | 域名注册人OSINT | WHOIS中的注册人邮箱/电话 → 反查同一人注册的所有域名 → 个人项目/测试站 | 个人注册的企业相关域名(通常零防护) |
| A-10.13 | 云端协作工具泄露 | 搜索目标在Notion/Confluence/Google Docs/飞书文档/语雀 的公开页面 | 内部文档/流程/架构图/会议记录 |
| A-10.14 | 离职员工追踪 | LinkedIn搜索前员工 → 其新公司是否仍用旧凭据/VPN？个人repo中有旧代码？ | 遗留访问/代码泄露 |

---

**维度 11：邮件基础设施情报**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-11.1 | MX 记录分析 | 邮件服务器地址 + 类型判断(自建Exchange/Postfix vs 第三方腾讯企业邮/Google Workspace/O365) | 邮件架构 |
| A-11.2 | SPF 策略分析 | TXT记录中SPF → `~all`(软拒绝=可伪造) vs `-all`(硬拒绝) → 包含的IP段 | 伪造可行性+额外IP |
| A-11.3 | DKIM 选择器枚举 | 常见选择器尝试(`default`/`google`/`selector1`/`s1`) → 验证DKIM配置 | DKIM绕过可行性 |
| A-11.4 | DMARC 策略 | `_dmarc.target.com` TXT → `p=none`(不处理=可伪造) / `p=quarantine` / `p=reject` | 邮件伪造可行性评估 |
| A-11.5 | SMTP 枚举 | 连接MX → VRFY/EXPN/RCPT TO 枚举用户是否存在 | 有效邮箱地址列表 |
| A-11.6 | 邮件头分析 | 触发注册/找回密码邮件 → 查看完整头(Received链/X-Originating-IP/内部主机名) | 内部IP/邮件路由/中间件 |

---

**维度 12：多协议/非HTTP端点发现**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-12.1 | WebSocket 端点 | JS搜索`ws://`/`wss://` + 常见路径(`/ws` `/socket` `/realtime` `/cable` `/hub`) + Upgrade探测 | WS攻击面 |
| A-12.2 | gRPC 端点 | 端口50051 + gRPC反射API(`grpc.reflection.v1alpha`) + `.proto`文件搜索 | gRPC服务结构+方法列表 |
| A-12.3 | GraphQL 端点 | 多路径尝试：`/graphql` `/gql` `/query` `/api/graphql` `/graphql/console` `/graphiql` + introspection(`{__schema{types{name}}}`) | 完整schema |
| A-12.4 | MQTT | 1883(明文)/8883(TLS) + 匿名连接 + topic枚举(`$SYS/#` `#`) | IoT消息流 |
| A-12.5 | Redis | 6379端口 + `INFO` `CONFIG GET *` 未授权 + 数据库内容 | 缓存数据/session/可能RCE |
| A-12.6 | Memcached | 11211端口 + `stats` `stats items` `stats cachedump` | 缓存内容(session/token) |
| A-12.7 | Elasticsearch | 9200端口 + `/_cat/indices` `/_search?q=*` 未授权 | 完整索引数据(通常含敏感信息) |
| A-12.8 | MongoDB | 27017端口 + 未授权连接 + `show dbs` `show collections` | 完整数据库 |
| A-12.9 | 数据库直连 | MySQL(3306)/PostgreSQL(5432)/MSSQL(1433)/Oracle(1521) → 默认凭据/空密码 | 直接数据库访问 |
| A-12.10 | 消息队列管理 | RabbitMQ(15672 guest/guest)/Kafka Manager/Celery Flower | 内部消息+可能的命令注入 |
| A-12.11 | 远程管理协议 | SSH(22)/RDP(3389)/VNC(5900)/Telnet(23) → banner+弱凭据 | 直接管理访问 |
| A-12.12 | CI/CD 面板 | Jenkins(8080)/GitLab(80/443)/Drone/ArgoCD/Kubernetes Dashboard | 代码执行/部署控制 |

---

**维度 13：防御层画像（攻击前必做 — 理解防御才能绕过防御）**

> **侦察不只是找资产，还要理解目标的防御能力。不了解防御就开始攻击 = 盲打被封。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-13.1 | WAF 规则边界探测 | 渐进式payload：`'` → `' OR 1=1` → `UNION SELECT` → `<script>` → `{{7*7}}` → `${7*7}` → `cmd` → 观察拦截阈值 | 精确的拦截规则集 |
| A-13.2 | WAF 绕过预研 | 根据WAF类型搜索已知绕过（编码/分块传输/HPP/Unicode/注释/大小写/换行） | 可用绕过技术列表 |
| A-13.3 | Rate Limit 画像 | 同一端点连续请求 → 记录阈值(N次/M秒) + 恢复时间 + 是否按IP/账号/session | 安全攻击速率 |
| A-13.4 | IP 封禁策略 | 触发WAF后：临时封(多久)/永久？封IP/封session/封账号？换IP后恢复？ | IP轮换策略 |
| A-13.5 | 账号安全策略 | 错误登录N次锁定？锁多久？CAPTCHA何时触发？MFA强制？密码复杂度？ | 暴力破解可行性 |
| A-13.6 | 安全头策略 | CSP(什么可执行)/CORS(谁可跨域)/X-Frame(可嵌入?)/HSTS/X-Content-Type | 客户端攻击约束 |
| A-13.7 | 验证码分析 | 类型(图片/滑块/短信/行为) + 何时触发 + 可否复用(同session多次有效?) + ddddocr可解? | 自动化约束 |
| A-13.8 | 输入过滤规则 | 各参数的字符限制/长度限制/格式验证 → 找到过滤不一致的参数 | 注入突破口 |
| A-13.9 | 错误处理差异 | 不同输入错误的响应差异(状态码/消息/响应时间) → 是否可用于枚举 | 信息泄露向量 |
| A-13.10 | 日志/监控推断 | 攻击后行为变化？管理员是否主动封禁？是否有实时告警？ | 隐蔽性要求级别 |

---

**维度 14：状态与会话模型理解**

> **不理解应用如何维护状态，就无法判断哪些攻击类适用。这决定了B阶段的攻击选型。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-14.1 | 会话机制识别 | Cookie-based Session / JWT(Header/Payload/Sig) / OAuth2 Token / API Key / 自定义 — **精确到格式** | 认证攻击选型 |
| A-14.2 | Token 解剖 | JWT→解码payload(用户信息/角色/过期/签名算法); Session ID→长度/字符集/可预测性; API Key→前缀/格式 | 伪造/篡改可行性 |
| A-14.3 | Token 生命周期 | 过期时间？刷新机制(refresh_token?)？登出时作废？并发会话限制？ | 持久性攻击策略 |
| A-14.4 | 多租户模型 | SaaS多租户？隔离级别(数据库/Schema/Row级/应用层)？租户标识在哪(子域/header/path/token)？ | 跨租户攻击面 |
| A-14.5 | 权限模型映射 | RBAC/ABAC/ACL？有哪些角色？角色层级？权限粒度(功能级/数据级/字段级)？ | 越权测试策略 |
| A-14.6 | 数据流图 | 用户输入 → 经过哪些处理(验证/转换/存储/渲染) → 在哪些地方再次输出 | 二阶攻击+存储型攻击面 |
| A-14.7 | 状态转换图 | 账号状态(注册→验证→活跃→锁定→删除)，订单状态等 → 非法状态转换？ | 业务逻辑攻击面 |

---

**维度 15：OOB 基础设施准备（盲测前提）**

> **盲注/SSRF/XXE/RCE 都依赖外部回调确认。没有OOB基础设施 = 无法验证盲攻击 = 漏掉大量漏洞。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-15.1 | DNS 回调服务 | interactsh(`oast.pro`/`oast.fun`) / dnslog.cn / 自建(`ns记录指向你的服务器`) | 盲SSRF/XXE/RCE/LDAP注入确认 |
| A-15.2 | HTTP 回调服务 | Burp Collaborator / requestbin / webhook.site / 自建Python HTTP server | 带外数据回传+盲XSS确认 |
| A-15.3 | 代理池验证 | 测试代理池连通性+目标可达性+IP地域分布+轮换速度 | 确认代理可用 |
| A-15.4 | 多测试账号 | 注册≥2个不同身份账号(不同邮箱) + 如有角色差异尽量获取不同角色 | 越权测试前提 |
| A-15.5 | payload hosting | 准备好恶意文件hosting(SVG/XML/HTML) 用于XXE/XSS/SSRF payload | 攻击payload就绪 |

---

**维度 16：Google Dorks 深度搜索（10+种模式逐个执行）**

| # | Dork 模式 | 目的 | 产出 |
|---|----------|------|------|
| A-16.1 | `site:target.com filetype:pdf\|doc\|xls\|ppt\|csv` | 敏感文档 | 内部资料/组织结构/技术文档 |
| A-16.2 | `site:target.com inurl:admin\|login\|manage\|dashboard\|panel\|console` | 管理入口 | 后台地址 |
| A-16.3 | `site:target.com inurl:api\|rest\|graphql\|swagger\|doc` | API端点 | API发现 |
| A-16.4 | `site:target.com ext:sql\|bak\|conf\|env\|log\|yml\|xml\|json` | 配置泄露 | 配置/日志/备份 |
| A-16.5 | `"target.com" password\|secret\|token\|api_key\|credential\|private_key` | 凭据泄露 | 在线泄露的凭据 |
| A-16.6 | `site:pastebin.com\|paste.ee\|ghostbin.co "target.com"` | Paste站 | 泄露的代码/配置/凭据 |
| A-16.7 | `site:trello.com\|notion.so\|atlassian.net "target.com"` | 项目管理 | 内部任务/架构/凭据 |
| A-16.8 | `inurl:"target.com" site:github.com\|gitlab.com\|bitbucket.org` | 代码引用 | 第三方集成代码 |
| A-16.9 | `"target.com" site:stackoverflow.com\|segmentfault.com\|csdn.net` | 开发者问答 | 内部技术细节/错误信息 |
| A-16.10 | `intitle:"index of" site:target.com` | 目录遍历 | 文件列表 |
| A-16.11 | `site:target.com inurl:upload\|file\|download\|export\|import\|backup` | 文件操作端点 | 上传/下载功能 |
| A-16.12 | `"target.com" inurl:dev\|test\|staging\|uat\|sandbox\|demo` | 非生产环境 | 测试环境(通常防护弱) |
| A-16.13 | `site:target.com inurl:callback\|redirect\|return\|next\|url\|goto\|link\|jump` | 重定向参数 | Open Redirect候选 |
| A-16.14 | `"target.com" site:shodan.io\|censys.io\|zoomeye.org` | 空间引擎索引 | 第三方已发现的暴露 |
| A-16.15 | `"target.com" filetype:wsdl\|asmx\|svc\|wadl` | Web Service描述 | SOAP/WCF接口发现 |
| A-16.16 | `site:target.com inurl:token\|session\|auth\|key\|secret\|jwt\|bearer` | 认证相关URL | 认证端点/泄露token |
| A-16.17 | `"target.com" "internal use only"\|"confidential"\|"do not distribute"\|"draft"` | 内部文档 | 泄露的内部资料 |
| A-16.18 | `site:target.com ext:action\|do\|jsp\|asp\|aspx\|php\|cgi` | 动态脚本 | 可能有漏洞的脚本 |
| A-16.19 | `"target.com" "phpinfo"\|"debug"\|"error"\|"stack trace"\|"exception"` | 调试信息 | 泄露的错误/调试页面 |
| A-16.20 | `site:target.com inurl:wp-content\|wp-admin\|wp-includes` | WordPress | CMS发现+插件枚举 |

---

**维度 17：JS/前端深度分析（不只是"提取URL"）**

> **JS分析不是`grep http`就结束了。前端代码是后端的完整蓝图——路由结构、权限逻辑、隐藏功能、特性开关都在里面。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-17.1 | JS文件全量收集 | 爬取所有引用的JS(含动态加载/chunk/vendor) + Source Map如果可达 | 完整JS代码库 |
| A-17.2 | API端点提取 | 正则匹配所有URL/路径模式 + fetch/axios/XMLHttpRequest调用分析 | 完整API端点清单 |
| A-17.3 | 密钥/token提取 | 高熵字符串 + 已知模式(API_KEY/SECRET/TOKEN/PASSWORD/PRIVATE) + Base64解码检查 | 凭据清单 |
| A-17.4 | 路由结构还原 | React Router/Vue Router/Angular路由定义 → 完整前端路由树(含需要认证的路由) | 功能全图+权限映射 |
| A-17.5 | 隐藏功能发现 | 搜索`admin`/`debug`/`test`/`internal`/`hidden`/`feature`/`flag`/`enable` 等关键词 | 前端门控的隐藏功能 |
| A-17.6 | Feature Flag/AB测试 | 搜索特性开关逻辑(`isEnabled`/`featureFlag`/`experiment`/`abTest`) | 可强制启用的隐藏功能 |
| A-17.7 | 权限检查逻辑 | 前端权限判断代码(`role`/`permission`/`isAdmin`/`canAccess`) → 绕过仅前端的权限 | 前端绕过策略 |
| A-17.8 | DOM Sinks 分析 | `innerHTML`/`document.write`/`eval`/`location`/`postMessage handler` | 客户端漏洞(DOM XSS) |
| A-17.9 | PostMessage 处理 | `addEventListener('message')` → origin验证？处理逻辑？ | 跨窗口攻击面 |
| A-17.10 | WebWorker/ServiceWorker | worker脚本内容分析 → 可能有独立的API调用/缓存逻辑 | 额外的API端点/缓存策略 |
| A-17.11 | 环境判断逻辑 | `process.env`/`NODE_ENV`/`DEBUG`/`development` → 开发模式启用条件 | 强制启用调试模式方法 |
| A-17.12 | GraphQL fragment/query | 所有gql查询/mutation定义 → 重建完整schema理解 | 精确的GraphQL攻击面 |
| A-17.13 | 错误处理逻辑 | try/catch中暴露的错误信息格式 + Sentry/Bugsnag DSN | 错误报告系统+debug信息收集 |

---

**维度 18：输入向量完整清单**

> **不只是URL参数。用户可控输入进入系统的每一个入口都是攻击面。遗漏一个输入向量 = 遗漏一类漏洞。**

| # | 输入位置 | 容易忽略的攻击点 |
|---|---------|-----------------|
| A-18.1 | URL路径段 | `/user/{name}/profile` — name做了路径穿越？SQL注入？ |
| A-18.2 | Query参数 | 标准测试目标 |
| A-18.3 | POST Body | JSON/Form/XML/Multipart — 每种格式有不同攻击向量 |
| A-18.4 | HTTP Headers | `Host`(Host Header攻击) / `X-Forwarded-For`(IP伪造) / `Referer` / `User-Agent`(SQL注入/日志注入) / `Accept-Language` |
| A-18.5 | Cookies | cookie值注入(SQL/XSS) + cookie名(如果可控) |
| A-18.6 | 文件上传 - 文件名 | 文件名命令注入(`; rm -rf /`) / 路径穿越(`../../etc/passwd`) |
| A-18.7 | 文件上传 - 内容 | SVG(XSS/SSRF) / XML(XXE) / PDF(JS执行) / Office(宏/XXE) / 图片(ImageTragick/EXIF注入) |
| A-18.8 | 文件上传 - MIME | Content-Type 与扩展名不匹配时的处理差异 |
| A-18.9 | JSON键名 | `{"__proto__":{"admin":true}}` / `{"constructor":...}` (原型污染) |
| A-18.10 | GraphQL变量 | 嵌套对象/数组中的注入 |
| A-18.11 | WebSocket消息 | WS帧中的所有字段 |
| A-18.12 | DNS域名(如果目标解析) | DNS重绑定 / 子域名内容注入 |
| A-18.13 | 邮件内容(如果触发处理) | 邮件主题/正文/附件 → 后台渲染时触发 |
| A-18.14 | 用户名/显示名 | 注册时存储 → 管理面板展示时触发二阶XSS/SSTI |
| A-18.15 | 回调URL/Webhook | SSRF / 内网访问 / 协议走私(gopher://) |
| A-18.16 | 导入文件(CSV/XML/JSON) | 公式注入(CSV `=cmd|`) / XXE(XML) / 大量数据DoS |
| A-18.17 | 搜索/排序/过滤参数 | 后端排序`ORDER BY`注入 / 过滤条件注入 / 搜索引擎注入 |
| A-18.18 | 富文本/Markdown输入 | XSS / SSRF(图片引用) / 命令注入(部分Markdown处理器) |

---

**维度 19：API Schema 完整重建**

> **从多个来源拼出完整的API图 — 单一来源永远不完整。**

| # | 来源 | 方法 | 补充了什么 |
|---|------|------|-----------|
| A-19.1 | API文档(如有) | Swagger/OpenAPI/GraphQL Schema 解析 | 官方定义的端点+参数+类型 |
| A-19.2 | JS/前端代码 | 路由+fetch调用分析(维度17) | 前端实际调用的端点(可能包含文档未列的) |
| A-19.3 | APK/移动端 | 反编译提取(维度20) | 移动端独有接口 |
| A-19.4 | 流量观察 | 实际使用功能时抓包 | 运行时动态发现 |
| A-19.5 | 历史(Wayback) | 历史文档/历史JS中的端点 | 已删除但可能仍在的旧接口 |
| A-19.6 | 错误信息 | 错误响应中暴露的路由/参数 | 内部端点/未文档化参数 |
| A-19.7 | 合并+对比 | 以上所有来源合并 → 找差异(有些源有、文档没有 = 隐藏API) | **完整且准确的API图** |

**对每个发现的API端点，记录：** 方法 / 路径 / 参数(名称+类型+必须?) / 认证要求 / 响应格式 / 来源

---

**维度 20：移动端/客户端深度（有APK时强制）**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-20.1 | 完整反编译 | jadx + Hermes反编译(React Native) + smali + dex2jar备用 | 完整源码 |
| A-20.2 | 自研代码定位 | 排除三方库包名(com.google/com.facebook/com.squareup等) → 定位自研 | 审计范围 |
| A-20.3 | Manifest 深度分析 | 权限/exported组件(activity/service/receiver/provider)/DeepLink scheme/intent-filter/allowBackup/debuggable/usesCleartextTraffic | 攻击面清单 |
| A-20.4 | URL/域名/IP 全提取 | Java代码+res/xml+assets+raw+so文件 strings+BuildConfig | 后端地图(种子扩展输入) |
| A-20.5 | 密钥/凭据全提取 | 高熵字符串 + Firebase(`google-services.json`) + AWS(`AKIA`开头) + 所有`*_KEY`/`*_SECRET`/`*_TOKEN` | 凭据清单 |
| A-20.6 | 认证逻辑完整还原 | token生成 → 存储位置 → 传输方式(Header/Cookie/Body) → 刷新机制 → 后端验证方式 | 认证攻击方案 |
| A-20.7 | 加密/签名完整还原 | 请求签名(HMAC/RSA/自定义) + 请求体加密(AES/DES/自定义) + 密钥来源 + nonce/timestamp | 能否独立构造请求 |
| A-20.8 | 独有API识别 | 移动端有而Web端没有的接口(通常加固更弱) | 高价值测试目标 |
| A-20.9 | 本地存储全景 | SharedPreferences/SQLite/文件/Keystore使用/加密实现 | 敏感数据+密钥 |
| A-20.10 | 多版本对比 | apkpure/apkmirror下载历史版本 → diff(密钥/接口/安全检查) | 旧版本泄露 |
| A-20.11 | 同开发者其他APP | Play Store/App Store搜索同公司所有APP → 共享代码分析 | 共享后端/共享密钥/共享漏洞 |
| A-20.12 | Native层(.so)深度 | `strings` + Ghidra/IDA函数分析 + JNI接口映射 + 加密算法识别(AES/RSA常量) | Native密钥/算法/隐藏逻辑 |
| A-20.13 | 网络安全配置 | `network_security_config.xml` → cleartext域/信任锚点/证书pin列表 | MITM可行性+pin绕过方案 |
| A-20.14 | WebView 攻击面 | `setJavaScriptEnabled`/`addJavascriptInterface`/`setAllowFileAccess`/`setAllowUniversalAccessFromFileURLs` | WebView→Native攻击链 |
| A-20.15 | 第三方SDK完整清单 | 所有集成SDK(友盟/极光/个推/微信/支付宝/Firebase/Bugly) → 各SDK版本 → CVE | SDK层攻击面 |
| A-20.16 | Root/Frida检测分析 | 检测点位置+检测方法 → 绕过方案(为动态分析做准备) | hook点确定 |
| A-20.17 | 推送通知基础设施 | FCM Server Key/APNs Key/极光AppKey → 验证推送能力 | 向任意用户推送(钓鱼) |
| A-20.18 | App Links/Universal Links | `assetlinks.json`/`apple-app-site-association` → 验证域名绑定 | DeepLink劫持可能性 |
| A-20.19 | 分析SDK token | Mixpanel/Amplitude/GrowingIO token → 能否读取分析数据 | 用户行为数据访问 |
| A-20.20 | 内嵌H5页面分析 | WebView加载的远程URL → 独立的Web攻击面(通常不在主域下) | 额外Web目标 |
| A-20.21 | Flutter/Dart逆向 | `libapp.so` → Dart snapshot分析(reFlutter/Doldrums) → 类名/方法/字符串提取 | Flutter应用的真实代码结构 |
| A-20.22 | React Native JS Bundle | `assets/index.android.bundle` 直接读取 → Hermes bytecode用`hbc-decompiler`反编译 | 完整RN业务逻辑(等同前端源码) |
| A-20.23 | 跨进程通信(IPC)完整分析 | Binder/AIDL/Messenger/ContentProvider URI scheme → 每个exported组件的输入验证 | 本地提权/数据窃取向量 |
| A-20.24 | Clipboard泄露 | 应用是否将敏感数据(token/密码/OTP)复制到剪贴板？其他应用可读取 | 本地敏感数据泄露 |
| A-20.25 | 后台截图保护 | 切后台时是否有遮罩？`FLAG_SECURE`设置？→ task switcher暴露敏感界面 | 敏感数据可视泄露 |
| A-20.26 | 生物识别绕过深度 | 指纹/面容验证 → 是否只在本地校验？绕过后直接获取token还是需要服务端二次验证？ | 认证绕过完整路径 |
| A-20.27 | 动态加载/热更新 | DexClassLoader/PathClassLoader/Tinker/Sophix → 加载URL+完整性校验？MITM替换？ | 代码注入(替换热更新包) |
| A-20.28 | Intent Scheme URL | `intent://` scheme在WebView中的处理 → `Intent.parseUri` → 组件调用 | WebView→任意组件调用链 |
| A-20.29 | APK签名方案 | V1/V2/V3签名 → V1-only=可注入Janus漏洞(APK+DEX双重身份) | APK篡改/重打包可行性 |
| A-20.30 | 运行时hook点规划 | 基于静态分析，列出Frida hook优先级列表：认证函数/加密函数/root检测/SSL pin | 动态分析执行计划 |
| A-20.31 | 推送消息劫持 | FCM/APNs registration token → 能否向目标设备推送？Server Key权限验证 | 钓鱼向量/社工入口 |
| A-20.32 | Backup提取 | `android:allowBackup="true"` → `adb backup` 提取应用数据(无需root) | 本地数据库/SharedPrefs/文件 |
| A-20.33 | 多渠道包对比 | Google Play/华为/小米/vivo/OPPO 不同渠道包 → diff(有些渠道包含调试代码) | 特定渠道的调试功能/额外接口 |
| A-20.34 | 应用沙箱逃逸 | `android:sharedUserId` + 自定义Permission(protection level) + 文件权限(MODE_WORLD_*) | 跨应用数据访问 |

---

**维度 21：认证流程完整映射**

> **认证不是一个点，是多条流。每条流都是独立攻击面。遗漏一条流 = 遗漏一类认证攻击。**

| # | 认证流 | 必须映射的内容 |
|---|--------|--------------|
| A-21.1 | 注册流 | 需要什么信息？验证什么(邮箱/手机/无)？可否批量注册？注册后默认权限？ |
| A-21.2 | 登录流 | 凭据类型(密码/短信/扫码)？错误响应差异(用户名枚举)？MFA何时触发？ |
| A-21.3 | 密码重置流 | token生成方式(可预测?)→发送到哪(邮箱/手机)→使用时验证什么→Host Header可注入? |
| A-21.4 | OAuth/SSO流 | 授权端点→redirect_uri验证严格度→state参数→token泄露路径 |
| A-21.5 | API认证 | API Key/JWT/Bearer Token→生成/分发/验证/刷新 完整生命周期 |
| A-21.6 | 会话管理 | 登出是否作废token？并发会话？设备绑定？IP变化处理？ |
| A-21.7 | MFA流程 | 何时触发？可否降级绕过？备用码？绑定流程安全？ |
| A-21.8 | 服务间认证 | 微服务间如何认证(mTLS/内网信任/service token)？→ SSRF可否冒充 |

---

**维度 22：错误信息系统性收集**

> **错误信息是系统最诚实的输出——它不装。系统性触发各类错误 = 系统性收集内部情报。**

| # | 触发方式 | 期望收集 |
|---|---------|---------|
| A-22.1 | 不存在的路径(404) | 框架名/版本/路径结构 |
| A-22.2 | 服务器错误(500) | 栈信息/内部路径/数据库类型/依赖版本 |
| A-22.3 | 参数类型错误 | 期望类型/内部字段名/ORM信息 |
| A-22.4 | 参数缺失 | 必须参数列表/内部命名 |
| A-22.5 | 认证过期/无效 | token格式要求/认证服务地址 |
| A-22.6 | 权限不足(403) | 所需权限名/角色信息 |
| A-22.7 | 超大输入 | 缓冲区信息/内存限制/框架限制 |
| A-22.8 | 特殊字符(`'` `"` `\` `{` `<` `%00`) | SQL片段/模板引擎名/解析器信息 |
| A-22.9 | Content-Type 不匹配 | 支持的格式/解析器信息 |
| A-22.10 | 并发请求 | 锁信息/数据库死锁/事务模型 |

**所有错误信息统一收集到 `error_intelligence.md`，作为攻击阶段参考。**

---

**维度 23：云基础设施ID提取**

> **如果目标在云上，提取云账号ID = 解锁云特定攻击路径。**

| # | 云平台 | 提取方法 | 用途 |
|---|--------|---------|------|
| A-23.1 | AWS Account ID | S3 bucket策略错误信息 / STS错误 / CloudTrail / IAM枚举 | IAM枚举/跨账号攻击 |
| A-23.2 | AWS Region | S3 URL / API endpoint 地域后缀 / 错误信息 | 精确定位资源 |
| A-23.3 | GCP Project ID | Firebase配置 / API错误信息 / OAuth client_id格式 | GCP资源枚举 |
| A-23.4 | Azure Tenant ID | `/.well-known/openid-configuration` / login.microsoftonline.com | Azure AD攻击 |
| A-23.5 | 阿里云 Account ID | OSS bucket / RAM ARN / 错误信息 | 阿里云资源枚举 |
| A-23.6 | 云服务使用清单 | 从所有来源汇总目标使用了哪些云服务(S3/Lambda/RDS/SQS...) | 云攻击面完整图 |

---

**维度 24：种子递归扩展**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-24.1 | 域名种子扩展 | 每个新发现域名 → 走维度1+2+4完整流程 | 递归发现的新资产 |
| A-24.2 | IP种子扩展 | 每个新发现IP → 走维度3完整流程 | 递归发现的新资产 |
| A-24.3 | API路径种子扩展 | 每个新发现路径 → 版本变体+同级推测+方法探测 | 隐藏端点 |
| A-24.4 | 密钥种子扩展 | 每个发现的密钥 → 验证+权限枚举+关联服务发现 | 密钥能打开的门 |
| A-24.5 | 组织名种子扩展 | 发现的子公司/品牌名 → 重新走维度1-4 | 组织全资产覆盖 |
| A-24.6 | **供应链种子扩展** | 识别到的开发商/外包商/MSP → 搜索其其他客户 → 共享模板/代码/凭据模式 | 供应链横向(一个外包商的漏洞=所有客户的漏洞) |
| A-24.7 | **第三方域名种子** | JS/CSS/iframe中引用的第三方域名 → 是否可接管？是否有配置错误？ | 第三方依赖攻击面 |
| A-24.8 | **动态发现种子** | 监控新增的子域名/IP/端口 → 立即走完整流程(新资产最脆弱) | 时间窗口利用 |
| A-24.9 | 收敛判断 | 新一轮扩展不再产出未知资产 → 收敛 | 侦察完整性确认 |

---

**维度 25：Analytics/Tracking ID 关联（高价值隐藏资产发现）**

> **同一个 Google Analytics ID / GTM ID / Facebook Pixel 出现在多个站点 = 同一组织运营。这个方法能发现所有其他侦察手段找不到的关联资产。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-25.1 | Google Analytics ID 提取 | 从JS/HTML中提取 `UA-XXXXX` / `G-XXXXX` / `GTM-XXXXX` | Tracking ID列表 |
| A-25.2 | 反向Analytics搜索 | 使用 BuiltWith/SpyOnWeb/Hacker Target 反查同ID的所有域名 | 同组织隐藏资产 |
| A-25.3 | Google Tag Manager | 提取GTM ID → `https://www.googletagmanager.com/gtm.js?id=GTM-XXX` 分析内嵌标签 | 集成的所有第三方服务+域名 |
| A-25.4 | Facebook Pixel | 提取fbq('init', 'XXXX') → 反查同Pixel的其他域名 | 关联资产 |
| A-25.5 | 广告网络ID | AdSense pub-ID / 百度统计ID / 友盟ID → 反查 | 更多同组织站点 |
| A-25.6 | Adsense/AdWords | 相同广告账户ID → 同一组织管理的所有站点 | 关联资产 |
| A-25.7 | 共享自定义JS | 非CDN公共库的自定义JS文件 → FOFA `body="custom-script-hash"` | 相同代码库的其他部署 |
| A-25.8 | SSH Host Key关联 | 相同SSH公钥出现在多IP → Shodan `ssh.hassh:HASH` | 同管理员/同Ansible管理的服务器 |

---

**维度 26：TLS/加密协议分析**

> **TLS配置暴露的信息比你想的多——支持的协议版本、密码套件、证书链都是攻击向量。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-26.1 | 协议版本枚举 | SSLv3/TLS1.0/1.1/1.2/1.3 支持情况(`testssl.sh`/`sslscan`) | 降级攻击可行性(POODLE/BEAST) |
| A-26.2 | 密码套件分析 | 支持的cipher列表 → 弱套件(RC4/DES/NULL/EXPORT)存在？ | 中间人攻击可行性 |
| A-26.3 | 证书验证行为 | 客户端证书要求？自签证书接受？证书链完整性？ | mTLS绕过策略 |
| A-26.4 | HSTS 策略 | Strict-Transport-Security 值分析：max-age/includeSubDomains/preload | HTTPS降级可行性 |
| A-26.5 | 证书 Key Size | RSA key长度(1024=可分解)/ECC曲线类型 | 密码学攻击可行性 |
| A-26.6 | 多节点证书对比 | 同域名不同IP/不同时间 → 证书是否一致？不同=多后端/不同配置 | 节点间安全差异 |
| A-26.7 | STARTTLS | 邮件/FTP等服务的STARTTLS支持 → 降级攻击可行性 | 明文通信劫持 |
| A-26.8 | Client Hello 指纹 | 观察目标发出的TLS Client Hello(如有SSRF) → 判断运行时/库版本 | 精确的运行时版本 |

---

**维度 27：内容/结构智能（应用层深度）**

> **不只是"找到了端点"——要理解应用的完整结构：表单、链接、重定向、元数据都是情报。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-27.1 | 表单完整清单 | 爬取所有HTML表单：action URL + method + 所有字段(含hidden) + 默认值 | 输入点全图+hidden字段(CSRF token/内部ID) |
| A-27.2 | 重定向链映射 | 跟踪每个URL的完整重定向链(301/302/303/307/308/meta refresh/JS redirect) | 重定向逻辑(组合Open Redirect) |
| A-27.3 | 链接图分析 | 所有内部链接→构建站点结构图 + 外部链接→第三方依赖 | 完整站点地图+外部服务关系 |
| A-27.4 | 元数据提取 | HTML meta标签：author/generator/description + OpenGraph + Twitter Card + Schema.org | 技术栈/作者/关联URL |
| A-27.5 | 文件元数据 | 下载可访问的PDF/DOC/图片 → EXIF/文档属性(作者/创建工具/内部路径/GPS) | 内部信息泄露 |
| A-27.6 | RSS/Atom Feed | `/feed` `/rss` `/atom.xml` → 内容结构+时间线+可能的内部引用 | 内部资源URL |
| A-27.7 | Canonical/Alternate | `link rel=canonical` + `hreflang` 标签 → 真实URL结构+多语言版本(可能不同服务器) | 真实路径+其他环境 |
| A-27.8 | crossdomain.xml | Flash/Silverlight跨域策略文件 → 信任的域名列表 | 信任关系图+可能的遗留flash入口 |
| A-27.9 | security.txt | `/.well-known/security.txt` → 安全联系/Bug Bounty信息/PGP key | 安全团队情报+过往漏洞暗示 |
| A-27.10 | humans.txt | `/humans.txt` → 开发团队成员/所用技术 | 人员情报 |
| A-27.11 | App Links验证 | `/.well-known/assetlinks.json`(Android) + `/apple-app-site-association`(iOS) | 绑定的APP包名/Team ID+关联域名 |
| A-27.12 | OpenID配置 | `/.well-known/openid-configuration` → 授权端点/token端点/支持的算法 | OAuth/OIDC完整端点+算法 |

---

**维度 28：行为指纹与集群分析**

> **相同的端点在不同条件下表现不同 — 这些差异本身就是情报：暴露了负载均衡、缓存层、地域路由。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-28.1 | 负载均衡检测 | 多次请求同URL → 观察响应差异(Server头/Set-Cookie/ETag/Response Body差异) | 多后端节点(安全配置可能不一致) |
| A-28.2 | 缓存行为分析 | 同URL加不同参数/头 → Age头/X-Cache头/响应时间差异 → 哪些被缓存？缓存键是什么？ | Cache Poisoning攻击面 |
| A-28.3 | 地域差异 | 通过不同国家代理访问 → 内容/重定向/功能差异 | 地域限制的功能(可绕过) |
| A-28.4 | 响应时间基线 | 建立每个端点的正常响应时间基线 → 后续时间盲注需要参照 | 时序攻击基准 |
| A-28.5 | User-Agent差异 | Desktop/Mobile/Bot/curl UA → 不同响应(Mobile可能暴露更多/Bot可能被拦截) | 隐藏内容/检测规则 |
| A-28.6 | HTTP/1.1 vs HTTP/2 | 同端点不同协议版本 → 行为差异(HTTP/2 可能绕过某些WAF规则) | 协议版本绕过 |
| A-28.7 | 会话状态差异 | 已登录/未登录/不同角色 → 同URL返回不同内容 → 精确理解权限模型 | 越权测试参照 |
| A-28.8 | 并发行为 | 快速并发同一请求 → 观察是否有锁/队列/降级 → 竞态条件预判 | 竞态攻击可行性 |

---

**维度 29：公开安全情报**

> **前人走过的路是你最好的地图。目标的已知漏洞历史、Bug Bounty披露、安全事件都是高价值情报。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-29.1 | CVE 历史 | NVD/CNVD搜索目标组织/产品的历史CVE → 哪些类型反复出现？ | 漏洞模式(同类问题大概率未彻底修复) |
| A-29.2 | Bug Bounty 公开报告 | HackerOne/Bugcrowd/补天 搜索目标 → 已披露的漏洞类型和位置 | 已知攻击面+修复质量评估 |
| A-29.3 | 安全事件/Postmortem | 搜索目标的公开安全事件报告/技术博客中的故障复盘 | 架构细节/曾经的弱点(可能回归) |
| A-29.4 | Exploit-DB/PoC | 搜索目标使用的技术栈+版本 → 公开exploit | 现成PoC |
| A-29.5 | GitHub Security Advisory | 目标依赖的开源项目的安全公告 | 依赖层漏洞 |
| A-29.6 | 技术博客分析 | 目标自己的技术博客/工程博客 → 架构选型/工具链/内部实践 | 精确架构信息 |
| A-29.7 | 会议演讲 | 目标技术团队在技术大会的演讲 → 通常暴露大量架构细节 | 内部系统名/组件/数据流 |
| A-29.8 | 暗网/地下论坛 | 搜索目标域名/品牌在暗网市场/Telegram泄露群组/Raidforums类论坛中的出现 | 已泄露数据/初始访问出售/内部员工交易 |
| A-29.9 | Censys/Shodan 历史事件 | 目标IP曾被标记为恶意/曾开放的危险端口+后来关闭(暗示曾被入侵并修复) | 历史安全事件痕迹 |
| A-29.10 | 安全厂商报告 | 360/奇安信/微步/知道创宇 威胁情报报告中是否提及目标(作为受害者或攻击基础设施) | 历史APT攻击痕迹 |
| A-29.11 | 漏洞赏金范围变化 | 如果目标有Bug Bounty → 历史范围变化(新增/移除的域名+scope) | 被移除=可能已修但仍可测/新增=新资产 |
| A-29.12 | 开源贡献分析 | 目标团队对开源项目的PR/Issue(GitHub contribution) → 暴露内部使用方式/遇到的bug | 内部问题+配置细节 |
| A-29.13 | Wayback Machine 安全配置对比 | 历史robots.txt/security.txt/CSP变化 → 安全策略演进 → 曾经宽松后收紧=曾出过事 | 安全事件时间线 |
| A-29.14 | 代码审计公开报告 | 搜索目标或其使用的组件的公开审计报告(如Trail of Bits/Consensys审计) | 专业审计发现(可能未全修) |

---

**维度 30：默认凭据与已知后门清单**

> **识别了技术栈就要立刻查默认凭据。这是最低成本高回报的检查。**

| # | 识别的技术 | 必须尝试的默认凭据/路径 |
|---|-----------|----------------------|
| A-30.1 | Spring Boot Actuator | 无认证访问 `/actuator/env` `/actuator/heapdump` → 直接凭据泄露 |
| A-30.2 | Tomcat | `tomcat/tomcat` `admin/admin` → `/manager/html` 部署war |
| A-30.3 | Jenkins | 匿名访问 + `admin/admin` → Script Console → RCE |
| A-30.4 | Elasticsearch | 无认证 `GET /` → 直接数据访问 |
| A-30.5 | Redis | 无密码 `AUTH` → `CONFIG SET` → 写文件/RCE |
| A-30.6 | MongoDB | 无认证连接 → `show dbs` |
| A-30.7 | RabbitMQ | `guest/guest` → 15672管理面板 |
| A-30.8 | Grafana | `admin/admin` → 数据源凭据泄露 |
| A-30.9 | Nacos | 无认证 `/nacos/v1/cs/configs` → 所有配置(含数据库密码) |
| A-30.10 | XXL-Job | `admin/123456` → 执行器RCE |
| A-30.11 | Druid Monitor | 无认证 `/druid/index.html` → SQL监控/session |
| A-30.12 | Swagger UI | 无认证 → 完整API调用能力 |
| A-30.13 | Docker Registry | 无认证 `GET /v2/_catalog` → 镜像列表→拉取→凭据 |
| A-30.14 | Kubernetes Dashboard | 无认证或`skip`按钮 → 集群完全控制 |
| A-30.15 | MinIO | `minioadmin/minioadmin` → 对象存储完全控制 |
| A-30.16 | Jupyter Notebook | 无token/空token → 代码执行 |
| A-30.17 | phpMyAdmin | `root/空` `root/root` → 数据库完全控制 |
| A-30.18 | 路由器/IoT | `admin/admin` `admin/password` 产品默认 → 网络设备控制 |
| A-30.19 | GitLab/Gitea | `root/5iveL!fe` `admin/admin` → 代码仓库 |
| A-30.20 | Zabbix | `Admin/zabbix` → 监控系统(含所有主机信息+可执行脚本) |

---

**维度 31：子域名高级技术（超越基础枚举）**

> **基础的subfinder+爆破只是起点。真正完整的子域名发现需要多种高级技术交叉。**

| # | 技术 | 方法 | 为什么基础方法找不到 |
|---|------|------|-------------------|
| A-31.1 | ASN全IP反向DNS | 获取目标ASN所有IP段 → 每个IP做PTR查询 | 不在常见子域名字典中 |
| A-31.2 | 证书SAN递归 | crt.sh找到的每个新域名 → 再查其证书SAN → 递归 | 关联域名不是子域名 |
| A-31.3 | 内容相似性聚类 | 对所有发现资产做响应体相似度聚类 → 相似内容=同源 | 不同域名但同后端 |
| A-31.4 | HTTP重定向追踪 | 访问所有IP:端口 → 跟踪重定向 → 目标地址可能是未知子域 | 被重定向隐藏 |
| A-31.5 | JS/HTML引用提取 | 从已知页面中提取所有 `src=` `href=` `action=` `url(` 引用 | 内部引用的未知域名 |
| A-31.6 | CORS Origin泄露 | 已知端点返回的 `Access-Control-Allow-Origin` 值 | 被信任的内部域名 |
| A-31.7 | CSP policy中的域名 | Content-Security-Policy 中 `connect-src` `script-src` 等白名单 | CSP中声明的所有关联域名 |
| A-31.8 | 邮件Header分析 | 收到的邮件中 Received/X-Mailer/List-Unsubscribe 等头中的域名 | 邮件系统内部域名 |
| A-31.9 | DNS暴力词表进化 | 将已发现子域名的命名模式(前缀/后缀/分隔符) → 生成定制词表 → 二次爆破 | 第一轮字典没有的模式 |
| A-31.10 | 响应中的 Cookie Domain | Set-Cookie的domain属性 → 可能揭示父域/同级域 | 隐含的域名层级 |

---

**维度 34：云资产深度枚举（确认目标在云上时强制）**

> **云环境的攻击面和传统服务器完全不同——IAM策略/存储桶/Serverless/元数据 是新维度。先精确枚举云资产，才能选对攻击路径。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-34.1 | 云提供商确认 | IP段归属(AWS/GCP/Azure/阿里云/腾讯云) + DNS CNAME特征(`.amazonaws.com`/`.azurewebsites.net`/`.cloudfront.net`) | 确认云平台 |
| A-34.2 | S3 Bucket枚举 | 目标名+常见后缀(`-prod`/`-backup`/`-dev`/`-staging`/`-assets`/`-uploads`/`-logs`) → `aws s3 ls s3://BUCKET` | 公开/可写/可列举的bucket |
| A-34.3 | GCS Bucket | `https://storage.googleapis.com/BUCKET` + `gsutil ls gs://BUCKET` | Google Cloud Storage |
| A-34.4 | Azure Blob | `https://ACCOUNT.blob.core.windows.net/CONTAINER?restype=container&comp=list` | Azure存储 |
| A-34.5 | 阿里云OSS | `BUCKET.oss-cn-REGION.aliyuncs.com` 列举测试 | 阿里云存储 |
| A-34.6 | Serverless函数发现 | API Gateway URL模式 + Lambda/Cloud Functions/Azure Functions特征响应头 | 无服务器函数端点 |
| A-34.7 | CloudFront/CDN OAI | CloudFront分发ID → 尝试直接访问S3(绕过CDN权限) | CDN后端直接访问 |
| A-34.8 | AWS Cognito | 从JS/APP中提取User Pool ID + Identity Pool ID → 未授权注册/配置获取 | 认证系统配置 |
| A-34.9 | Firebase完整枚举 | Realtime DB + Firestore + Storage + Auth + Functions + Hosting → 逐个测试权限 | Firebase全维度 |
| A-34.10 | Terraform State暴露 | `.terraform/` / `terraform.tfstate` 在S3/HTTP → 完整基础设施定义+可能含密钥 | 完整云架构+凭据 |
| A-34.11 | CloudTrail/审计日志暴露 | S3 bucket中的CloudTrail日志 / Azure Activity Log公开 | API调用历史(含内部操作) |
| A-34.12 | ECR/GCR/ACR镜像 | 容器注册中心未认证访问 → `docker pull` → 镜像分析(硬编码凭据/源码) | 容器镜像内容 |
| A-34.13 | SNS/SQS/EventBridge | 消息队列/事件总线 → 未授权订阅/发布/读取 | 内部事件流 |
| A-34.14 | API Gateway未授权 | AWS API Gateway端点 → 无API Key也能调用？缺失授权器？ | 后端Lambda直接调用 |
| A-34.15 | 云函数环境变量 | 函数错误信息/源码泄露 → 环境变量(含数据库密码/API密钥) | 凭据提取 |

---

**维度 35：容器/K8s/微服务侦察**

> **现代应用大概率跑在容器中。容器编排(K8s)引入了全新的攻击面——Service Account/RBAC/网络策略/Sidecar。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-35.1 | K8s API暴露 | 6443/8443/443端口 → `GET /api` `GET /version` 未授权 | K8s集群发现 |
| A-35.2 | Kubelet暴露 | 10250端口 → `/pods` `/run` `/exec` 未授权 | Pod列表+可能RCE |
| A-35.3 | etcd暴露 | 2379端口 → `etcdctl get / --prefix` → 所有K8s secret(含token/密码) | 集群所有密钥 |
| A-35.4 | K8s Dashboard | 未授权Dashboard / `skip`按钮绕过认证 | 集群完全控制 |
| A-35.5 | Docker Registry | 5000端口 → `GET /v2/_catalog` → `GET /v2/IMAGE/manifests/latest` | 镜像列表+拉取分析 |
| A-35.6 | Docker API | 2375/2376端口 → `GET /containers/json` → `POST /containers/create` | 容器RCE |
| A-35.7 | Helm Chart泄露 | `/charts/` 目录 / Helm repo暴露 → Chart中的values.yaml(含默认配置/密码) | 部署配置+凭据 |
| A-35.8 | Service Mesh | Istio/Envoy sidecar → 15000(Envoy admin)/15001/15006端口 → 服务拓扑 | 微服务完整地图 |
| A-35.9 | Prometheus/Grafana | 9090(Prometheus)/3000(Grafana) → metrics中含服务名/IP/端口/请求路径 | 内部服务发现 |
| A-35.10 | Consul/etcd服务发现 | 8500(Consul UI)/2379(etcd) → 服务注册表 = 完整微服务清单 | 所有内部服务+地址 |
| A-35.11 | 容器逃逸预判 | 从外部判断容器环境：Docker特征响应头/cgroup限制提示/hostname格式(随机hash) | 是否容器+逃逸可行性 |
| A-35.12 | Ingress配置泄露 | K8s Ingress Controller暴露的路由规则 → 所有内部服务映射 | 内部路由表 |

---

**维度 36：API高级发现与协议分析**

> **现代应用的API不只是REST——gRPC/GraphQL/WebSocket/SSE/MQTT 各有不同的发现和攻击方式。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-36.1 | REST API版本全量 | `/api/v1/` `/api/v2/` ... `/api/v9/` + `/v1/` `/v2/` ... 逐个测试存在性 | 所有API版本(旧版本=旧漏洞) |
| A-36.2 | API端点模糊发现 | 基于已知端点做推测：`/users`→`/users/export`/`/users/import`/`/users/bulk`/`/users/search`/`/users/admin` | 未文档化端点 |
| A-36.3 | HTTP方法全量 | 每个端点测试所有HTTP方法(含PROPFIND/MOVE/COPY/MKCOL for WebDAV) | WebDAV/隐藏方法 |
| A-36.4 | Content-Type变异 | 同一端点用不同Content-Type发送：`application/json`→`application/xml`(可能触发XXE)/`text/plain` | 隐藏的XML解析器 |
| A-36.5 | gRPC服务枚举 | 50051端口 + `grpcurl -plaintext host:port list` + reflection API | gRPC全量方法 |
| A-36.6 | Protobuf逆向 | 从APK/JS中提取`.proto`定义 / 从流量中推断protobuf结构 | 二进制协议结构 |
| A-36.7 | SOAP/WSDL | `?wsdl` / `.asmx?wsdl` → 解析所有操作+参数类型 | 旧式Web Service完整接口 |
| A-36.8 | JSON-RPC | `/jsonrpc` 端点 + `{"method":"system.listMethods"}` | RPC方法列表 |
| A-36.9 | Server-Sent Events | `/events` `/stream` `/notifications` → 订阅后观察数据流内容 | 实时数据泄露 |
| A-36.10 | 批量端点 | `/batch` `/bulk` `/graphql`(多query) → 一次请求多操作 | 批量操作(绕过rate limit) |

---

**维度 37：暗网/地下情报（目标已被关注过吗？）**

> **你不是第一个看这个目标的人——暗网论坛/Telegram/数据交易市场可能已有历史泄露数据、已出售的访问权限、或他人的踩点记录。不用自己从零开始。**

| # | 情报源 | 具体操作 | 产出 |
|---|--------|---------|------|
| A-37.1 | 凭据泄露库 | 搜索目标域名邮箱(dehashed/snusbase/breachDirectory/HIBP) → 历史泄露密码 | 可复用的凭据(密码复用率极高) |
| A-37.2 | Telegram频道 | 搜索目标名/域名/IP in 黑产频道(combolist/logs/access) | 已出售的VPN/RDP/初始访问 |
| A-37.3 | 暗网论坛 | 搜索目标in RaidForums存档/BreachForums/XSS.is/Exploit.in | 历史攻击讨论/泄露的内部文档 |
| A-37.4 | Stealer Logs | 搜索目标域名in RedLine/Raccoon/Vidar日志市场 | 员工浏览器保存的凭据(包含内部系统) |
| A-37.5 | 勒索软件泄露站 | 搜索目标in LockBit/BlackCat/Cl0p等shame site存档 | 历史被勒索=可能有大量内部数据已泄露 |
| A-37.6 | Paste站 | 搜索目标in Pastebin/GhostBin/PrivateBin/0bin(Google cache) | 泄露的配置/凭据/内部通信 |
| A-37.7 | 初始访问经纪人(IAB) | 监控Access-as-a-Service市场(Genesis/Russian Market) → 目标的active session cookies | 直接复用session绕过所有认证 |
| A-37.8 | 供应商泄露 | 目标的供应商/SaaS被攻破 → 间接泄露目标数据 | 通过供应链间接获取凭据 |
| A-37.9 | 代码泄露 | GitHub/GitLab以外：bitbucket私仓泄露/pastebin代码片段/反编译发布的工具 | 内部代码逻辑/密钥 |
| A-37.10 | DNS历史异常 | 目标域名是否曾被劫持(DNS history异常指向)/是否曾有域名过期事件 | 历史安全事件=可能仍有残留后门 |

---

**维度 38：第三方SaaS/集成枚举（间接攻击面）**

> **目标不是孤岛——它连接着10-50个第三方SaaS。每个集成点都是一个信任传递=潜在绕过路径。**

| # | SaaS类型 | 发现方法 | 攻击意义 |
|---|---------|---------|---------|
| A-38.1 | Slack/Teams Webhook | JS/配置文件中搜索`hooks.slack.com`/`webhook.office.com` | Webhook URL泄露→向内部频道发送钓鱼/社工 |
| A-38.2 | Jira/Confluence | 搜索`atlassian.net`子域 + Google Dork `site:*.atlassian.net "target"` | 公开的项目/文档→内部结构/漏洞追踪 |
| A-38.3 | Sentry/错误追踪 | JS中的DSN(`https://*.ingest.sentry.io`) / 公开Sentry项目 | Source Map/错误详情/内部路径泄露 |
| A-38.4 | Analytics/CDP | Google Analytics ID / Segment / Mixpanel / Amplitude → 关联其他站点 | 发现未公开的关联资产 |
| A-38.5 | CI/CD外部 | CircleCI/Travis/GitHub Actions公开build log搜索 | 构建日志泄露环境变量/内部URL/凭据 |
| A-38.6 | 邮件服务 | SendGrid/Mailgun/SES → DNS记录(SPF/DKIM)中确认 + API密钥搜索 | 泄露密钥→代发任意邮件(钓鱼) |
| A-38.7 | 支付集成 | Stripe/PayPal/微信/支付宝 → JS/APP中提取publishable key | Publishable key→确认商户+可能的测试模式 |
| A-38.8 | CDN/WAF管理 | CloudFlare/AWS WAF/Akamai → 管理面板凭据泄露=控制防御层 | 关闭WAF规则=门户大开 |
| A-38.9 | 文档/知识库 | Notion/GitBook/ReadTheDocs公开页面 → `site:notion.so "target"` | 内部文档/API文档/架构图泄露 |
| A-38.10 | OAuth集成 | 目标作为OAuth Client连接的IdP(Google/GitHub/微信) → client_id提取 | 确认OAuth流程→redirect_uri攻击 |
| A-38.11 | 存储服务 | 非AWS的存储：Backblaze B2/Wasabi/DigitalOcean Spaces/MinIO | 配置不当的存储桶(不只查S3/OSS) |
| A-38.12 | 日志/监控 | Datadog/NewRelic/Grafana公开实例 → Google Dork搜索 | 性能数据/内部指标/服务拓扑泄露 |

---

**维度 39：物理/地理/网络拓扑情报**

> **知道目标在哪（物理位置+网络位置）决定了你的攻击路径是走公网还是有近距离选项。**

| # | 情报类型 | 获取方法 | 攻击意义 |
|---|---------|---------|---------|
| A-39.1 | 办公地点 | 招聘网站/LinkedIn/企业官网/工商注册/Google Maps | 物理社工/WiFi攻击/尾随/设备植入的前提 |
| A-39.2 | 数据中心位置 | IP地理定位+whois+traceroute+机房商公开客户列表 | 确认托管商=确认同机房邻居+内网范围 |
| A-39.3 | BGP/ASN拓扑 | `bgp.he.net`/RIPE/APNIC → ASN归属+上游+peer+IP前缀 | 完整IP范围(比DNS发现多)+网络边界 |
| A-39.4 | Anycast探测 | 多地理位置traceroute(RIPE Atlas/Looking Glass) → 同域名不同后端 | 不同PoP可能不同安全策略 |
| A-39.5 | 互联点/IXP | PeeringDB查询目标ASN的互联信息 | 了解网络路径选择+可能的流量劫持点 |
| A-39.6 | WiFi/BSSID | wigle.net搜索目标公司名/地址附近的AP | 确认无线网络名称+可能的弱加密 |
| A-39.7 | ISP/上游 | traceroute+BGP path → 确认ISP和上游提供商 | ISP级别过滤策略/DDoS防护能力推断 |
| A-39.8 | 分支机构网络 | 子公司/分支/远程办公VPN → 安全策略通常低于总部 | 迂回路径：攻破分支→横向到总部 |

---

**维度 40：社工/钓鱼面侦察（攻击人的信息准备）**

> **技术攻击面之外，人是最大的攻击面。侦察人=为社工/钓鱼/物理攻击准备弹药。**

| # | 情报类型 | 获取方法 | 攻击意义 |
|---|---------|---------|---------|
| A-40.1 | 邮箱格式 | Hunter.io/phonebook.cz/目标官网/LinkedIn → 推断格式(`name@`/`first.last@`) | 构造有效邮箱列表(针对性钓鱼) |
| A-40.2 | 关键人员 | LinkedIn搜索IT/安全/运维/CTO → 确认决策者和技术管理者 | 鱼叉式钓鱼目标+社工对象 |
| A-40.3 | 技术偏好 | 员工GitHub/博客/演讲/StackOverflow → 使用什么技术 | 确认内部技术栈+构造可信钓鱼 |
| A-40.4 | 邮件验证 | SMTP RCPT TO验证/catchall检测/bounce测试 | 确认邮箱是否真实存在 |
| A-40.5 | 社交媒体 | Twitter/微博/朋友圈/即刻 → 员工抱怨/晒工位照片/技术讨论 | 内部信息泄露(系统截图/WiFi密码/门禁系统) |
| A-40.6 | 供应商关系 | 目标用什么品牌的安全产品/IT外包商/咨询公司 | 冒充供应商的社工/钓鱼场景 |
| A-40.7 | 组织架构 | LinkedIn部门+人数推断/招聘JD中的汇报关系 | 确认谁能授权什么/冒充上级 |
| A-40.8 | 文化/语言 | 官网/公众号/内部泄露文档的语言风格/称呼方式 | 钓鱼邮件的语言风格匹配 |
| A-40.9 | 时区/作息 | 社交媒体发布时间/公开会议日程/招聘中的工作时间 | 确认最佳攻击时间窗口(非工作时间) |
| A-40.10 | 安全意识水平 | 是否有安全培训公告/钓鱼演练/安全月活动 | 评估社工难度+避免触发已训练的警觉 |

---

**维度 41：AI/LLM 资产与模型服务侦察（2026年独立高价值攻击面）**

> **AI/LLM 已从实验性技术变为生产基础设施。模型推理服务、向量库、Agent 网关、训练管线各自暴露独立攻击面——数据投毒、Prompt 注入、模型窃取、训练数据泄露、向量库未授权。传统渗透盯 Web，现代渗透必须盯 AI 服务面。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-41.1 | LLM 推理服务暴露 | 8000/8080/11434 端口 → OpenAI 兼容 `/v1/models` `/v1/completions` 未授权 / Ollama `11434/api/tags` 未授权列出全部本地模型 | 模型清单+可能直接调用推理 |
| A-41.2 | vLLM/SGLang/TGI 指纹 | 8000 vLLM `/v1/models` `/metrics`(泄露 GPU/请求量) / SGLang `/get_model_info` / TGI 无 `--disable` 时 `--model` 元数据泄露 | 推理服务版本+模型+GPU 规格 |
| A-41.3 | 向量数据库未授权 | Milvus `19530` `ListCollections` / Qdrant `6333/collections` / Weaviate `8080/v1/schema` / Chroma `8000/api/v1/collections` / Pinecone(云凭据) → 全量知识库枚举 | 嵌入向量库=语义化的内部数据全泄露 |
| A-41.4 | LangChain/LlamaIndex 端点 | `/docs` Swagger 暴露 Agent 工具清单 / `/chain` `/agent` 调试端点未关 / `/playground` 在线调试 → 工具调用能力泄露 | Agent 可用工具列表=可被 Prompt 注入劫持的攻击面 |
| A-41.5 | 模型文件/权重泄露 | HuggingFace Hub 私有空间泄露 / S3/OSS 中 `.safetensors` `.bin` `.gguf` `.ckpt` `.pt` 文件 / `.env` 中 `HF_TOKEN` `OPENAI_API_KEY` | 模型权重(商业机密)+厂商 API Key |
| A-41.6 | Prompt/系统指令泄露 | JS 中 grep `You are` `system:` `<\|im_start\|>` `INSTRUCTION` / `/system_prompt` 调试端点 / APK 中 assets 的 prompt 模板 | 系统提示词=业务逻辑+越狱线索 |
| A-41.7 | 训练数据/Dataset 暴露 | `/data` `/datasets` `/training` 目录 / Jupyter Notebook `.ipynb` 暴露(含输出) / MLflow `5000` tracking server 未授权 → 实验记录+数据路径 | 训练样本路径+特征工程+超参 |
| A-41.8 | RAG 知识源枚举 | 从响应指纹 RAG 检索痕迹(引用来源/文档名/页码) / `/retrieve` `/search` `/query` 端点直接调用绕过 LLM 层 | 知识库内容范围+检索接口 |
| A-41.9 | AI 网关/路由层 | LiteLLM `4000` `/admin` `/keys` / Portkey / Kong AI Gateway / One-API `3000` 默认 admin/123456 → 路由规则暴露上游真实模型提供商+密钥分发 | 网关配置+上游密钥分发逻辑 |
| A-41.10 | Agent/MCP 服务暴露 | MCP(Model Context Protocol) server SSE/stdio 端点 / AutoGPT/CrewAI dashboard / `n8n` `5678` AI workflow 未授权 / Dify `3000` 默认 → 工具执行权限 | Agent 工具执行权=RCE 跳板 |
| A-41.11 | Guardrail/安全层绕过预判 | 响应识别 NeMo Guardrails/Lakera/Prompt Shield 指纹 / 测试已知越狱模板(DAN/编码/分隔符注入) → 评估防护强度与边界 | 防护边界+可绕过的攻击面 |
| A-41.12 | 模型 API Key 泄露全链路 | grep `sk-` `sk-ant-` `sk-or-` `AIza`(Gemini) `claude-` / Wayback 历史 / Git 历史 / Stealer Logs → OpenAI/Anthropic/Google/Groq/Together/Mistral 账号 | 多家 LLM 厂商 API Key=直接计费+数据外泄 |

---

**维度 42：数据存储与分析平台侦察（非关系型+大数据+湖仓）**

> **传统渗透盯 MySQL/MSSQL，但现代数据栈是 ClickHouse/Doris/Trino/Druid/Iceberg/MinIO/Kafka——它们默认弱认证或无认证，且存储的是全量业务数据。BI 工具更是所有数据源凭据的集中地。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-42.1 | ClickHouse 暴露 | 8123(HTTP)/9000(native) → `/?query=SELECT+version()` 默认无密码 / `system.tables` `system.databases` 全量枚举 | 全库结构+SQL 注入面 |
| A-42.2 | Apache Doris/StarRocks | 8030(FE)/9030(MySQL 协议) → 默认 root 无密码 / `SHOW DATABASES` | MPP 数据库全量数据 |
| A-42.3 | Trino/Presto | 8080 → `/v1/query` `/v1/node` 未授权 / `SHOW CATALOGS` → 联邦查询串到内部所有数据源(MySQL/Hive/Kafka) | 跨数据源清单=所有后端数据源 |
| A-42.4 | Apache Druid | 8888 → `/druid/coordinator/v1/datasources` 未授权 / inline 数据摄入+JS 引擎=历史 RCE(CVE-2021-25646) / CVE-2023-33155 | 数据源清单+RCE 历史 |
| A-42.5 | Elasticsearch/OpenSearch | 9200 → `/_cat/indices` `/_search` 默认无认证 / 旧版脚本引擎 RCE(CVE-2015-1427) / search 泄露全量文档 | 全量索引文档 |
| A-42.6 | MinIO/S3 兼容存储 | 9000(API)/9001(Console) → `mc` 匿名列举 / `MINIO_ROOT_PASSWORD` 泄露 / 桶公开列举+目录遍历 | 对象存储全量文件 |
| A-42.7 | Kafka/Redpanda | 9092(PLAINTEXT 无 SASL)/8082(REST)/akhq/`9000` 控制台 → 直接 produce/consume / `__consumer_offsets` 枚举消费者组 | 消息流全量窃听+投毒 |
| A-42.8 | Redis/Memcached/Tair | 6379/11211 → 无密码 `INFO` `CONFIG GET dir` / 主从同步 RCE / cron/SSH 写 | 缓存数据+可能的 RCE |
| A-42.9 | MongoDB/Cassandra/HBase | 27017/9042/16010 → 无认证 `show dbs` / Cassandra `DESCRIBE KEYSPACES` / HBase Master UI | NoSQL 全量数据 |
| A-42.10 | 湖仓元数据(Iceberg/Delta/Hudi) | Hive Metastore 9083 / Nessie 19120 / Unity Catalog → 表元数据+存储路径 → 再去对象存储定位 Parquet 文件 | 数据湖表清单+物理路径 |
| A-42.11 | BI/SQL IDE 暴露 | Apache Superset 8088(默认 admin/admin) / Metabase 3000(CVE-2023-38646 RCE) / Redash / Dremio 9047 → 数据库连接串泄露 | BI 工具=所有数据源凭据集中地 |
| A-42.12 | 数据管线编排 | Airflow 8080 / Dagster 3000 / Prefect → DAG/代码中硬编码的连接串/密钥 / Connections 明文 | 数据管线=凭据+数据流向图 |

---

**维度 43：身份提供商(IdP)与目录服务专项（信任中枢）**

> **IdP 是整个组织的信任根——攻破 IdP=攻破所有下游。Okta/Keycloak/Auth0/AD/LDAP 的配置错误、Token 签发、SCIM 同步、联邦信任、AD CS 证书滥用，每一条都是横向移动的高速公路，且往往能绕过用户层 MFA。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-43.1 | IdP 实例发现与指纹 | `.well-known/openid-configuration` / `.well-known/oauth-authorization-server` → 确认 Okta(`okta.com`/`oktapreview.com`)/Keycloak(`/realms/`)/Auth0(`auth0.com`)/AzureAD(`login.microsoftonline.com`)/Authentik/Authelia/Casdoor | IdP 厂商+版本+租户ID |
| A-43.2 | Keycloak 未授权管理 | 8080/8443 → `/realms/master` `/admin/realms` / 旧版 `<18` 管理控制台默认 admin/admin / realm 导出 `/realms/{r}/.well-known` | realm 清单+用户导出可能性 |
| A-43.3 | Okta 租户枚举 | `<tenant>.okta.com/api/v1/users`(需 token) / `/.well-known/okta-organization` / 用户存在性探测(登录响应差异) / API Token 泄露 | 租户配置+用户枚举+SSO 目标 |
| A-43.4 | OAuth/OIDC 配置缺陷 | `redirect_uri` 校验宽松(通配/未校验 scheme) / `state` 缺失 / PKCE 未强制 / `response_type=token`(隐式流) / `/register` 开放动态客户端注册 | 账号接管路径(redirect 劫持) |
| A-43.5 | SAML 联邦信任 | `FederationMetadata.xml` `/saml2/metadata` → 提取证书/EntityID/ACS URL / 证书复用(XSW 签名包装) / 注释掉签名验证 | SSO 绕过+身份伪造 |
| A-43.6 | SCIM 用户同步 | `/scim/v2/Users` → token 泄露可创建/修改用户 / 同步方向(出站/入站)决定能否直接注入高权限用户 | 身份注入入口 |
| A-43.7 | JWT/JWE 弱配置 | `alg:none` / `HS256` 对称密钥泄露 / `kid` 路径注入 / `jku`/`x5u` 外部密钥加载 / 算法混淆(RS256→HS256) | Token 伪造=任意身份 |
| A-43.8 | Active Directory/LDAP | 389/636/3268(GC) → 匿名 `nmap ldap-*` / `ldapsearch` 匿名转储 / LDAPS 证书 / AD CS ESC1-ESC8 滥用面 | 域内对象+证书模板滥用 |
| A-43.9 | AD CS/PKI 滥用 | 445/CertSrv `/certsrv` `/certsrv/mscep/` / ESC1(模板可写+ENROLLEE_SUPPLIES_SUBJECT)/ESC8(HTTP) → 证书申请=任意用户登录 | 持久化证书=隐蔽后门 |
| A-43.10 | MFA 绕过面 | SIM-swap 面(手机号泄露)/推送疲劳(Okta push)/TOTP 重置流程/Azure CAE 缺陷/MFA 注册端点未保护 | MFA 旁路路径 |
| A-43.11 | 服务账号/机器身份 | OAuth Client Credentials `client_secret` 泄露 / Service Principal 过宽权限 / `/.well-known` 中 `grant_types` 含 `client_credentials` → 机器间信任面 | 机器身份滥用=绕过用户 MFA |
| A-43.12 | IdP 审计日志/事件暴露 | Okta System Log API token 泄露 / Keycloak events `/realms/{r}/events` 未授权 / Azure Sign-in Logs → 登录行为情报 | 用户行为+凭证有效性情报 |

---

**维度 44：VPN/远程访问入口侦察（内网跳板）**

> **VPN/零信任网关/堡垒机是内网的第一道门，也是最常被攻破的入口。历史 CVE(Ivanti/Pulse/Fortinet/Citrix/PAN-OS)叠加上弱 MFA/凭据重用/推送疲劳，远程访问面往往是整条攻击链的起点。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-44.1 | SSL VPN 设备指纹 | 443/8443/4433 → Fortinet(`/remote/login`)/Pulse Secure(`/dana-na/auth/`)/Cisco AnyConnect(`/+CSCOE+/`)/SonicWALL(`/sslvpnLogin.html`)/Array AG(`/logon.php`)/Ivanti Connect Secure(`/dana-na/auth/url_default/welcome.cgi`) | VPN 厂商+型号+版本 |
| A-44.2 | Ivanti Connect Secure | `/api/v1/configuration` 元数据泄露 / CVE-2023-46805+CVE-2024-21887(认证绕过+RCE) / CVE-2025-0282(栈溢出) / MR4 补丁绕过史 | 认证绕过+RCE 链 |
| A-44.3 | Fortinet FortiGate SSL VPN | `/remote/error` 泄露内部路径 / CVE-2018-13379(凭据泄露,老版本仍存留)/CVE-2024-21762/CVE-2024-23113 / `/remote/loginredir` | 凭据泄露+RCE |
| A-44.4 | Pulse Connect Secure | `/*.cgi` 路径 / CVE-2019-11510(任意文件读取,经典)/CVE-2020-8260/CVE-2021-22893 / 管理后台 `/dana-admin/` | 文件读取+RCE |
| A-44.5 | Cisco AnyConnect/ASA | `/+CSCOE+/logon.html` / CVE-2023-20269(双因素绕过)/CVE-2024-20353/CVE-2024-20359 / WebVPN 跨站脚本历史 | MFA 绕过+RCE |
| A-44.6 | Citrix NetScaler/ADC | `/cvp/` `/logon/LogonPoint/` / CVE-2023-3519(RCE)/CVE-2023-49611(信息泄露)/CVE-2019-19781(经典目录穿越) | RCE+配置泄露 |
| A-44.7 | Palo Alto GlobalProtect | `/global-protect/login.esp` / CVE-2024-3400(PAN-OS 命令注入,无需认证)/CVE-2025-0108(路径越权) / 管理面板 `:4443` | 未授权 RCE |
| A-44.8 | 零信任网关(ZTNA) | Cloudflare Access/Zscaler ZTNA/Twingate/Tailscale / `/.well-known/` 配置 / 设备指纹/posture 检查弱点 / SSO 信任链 → 绕设备校验 | ZTNA 绕过面 |
| A-44.9 | 堡垒机/跳板机 | JumpServer 8080/2222(CVE-2024-29201 越权/CVE-2023-42820)/齐治/行云管家 / 默认凭据 `admin/Admin@123` / SSH `ProxyJump` 配置泄露 | 内网统一入口+凭据 |
| A-44.10 | 远程桌面/SSH 入口 | 3389(RDP)/22(SSH)/5900(VNC)/5985(WinRM)/445(SMB) 公网暴露 / BlueKeep(CVE-2019-0708)/PrintNightmare / SSH 密钥泄露(`authorized_keys` 信任链) | 直接内网入口 |
| A-44.11 | SD-WAN/分支互联 | Meraki(`meraki.com`)/VeloCloud/Silver Peak 管理面 / IPSec IKE 500/4500 / GRE 隧道 / BGP 179 暴露 | 分支网络拓扑+隧道劫持面 |
| A-44.12 | VPN 凭据来源(配套) | Wayback 历史登录页 / 泄露库中 `@target` 邮箱+密码重用 / 员工 OneNote/Keepass 泄露 / 钓鱼仿冒 VPN 登录页 / MFA 推送疲劳 | 有效 VPN 凭据获取路径 |

---

**维度 45：监控/可观测性栈侦察（内部全景泄露）**

> **监控栈(Prometheus/Grafana/ELK/Jaeger/Telegraf)的设计目的是"看清一切"——所以一旦未授权访问，等于拿到了内部服务拓扑、性能数据、日志(含密钥)、链路追踪(含请求体)。这是被低估的高价值泄露面，且常被防御方忽视。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-45.1 | Prometheus 暴露 | 9090 → `/api/v1/targets` `/api/v1/status/config` `/metrics` 未授权 → targets 中含所有被监控内部服务 IP/端口/job 名 | 内部服务完整清单+地址 |
| A-45.2 | Grafana 未授权/默认凭据 | 3000 → 默认 `admin/admin` / `/api/datasources` 列出所有数据源连接串(含 DB 密码) / `/api/admin/settings` / CVE-2021-43798(任意文件读取) | 全部数据源凭据集中泄露 |
| A-45.3 | Alertmanager | 9093 → `/api/v1/alerts` `/api/v2/silences` 未授权 → 告警规则中含内部端点/阈值/业务逻辑 + 可创建 silence 关闭告警 | 告警规则+可静音防御 |
| A-45.4 | Loki/Tempo/Jaeger | 3100(Loki)/3200(Tempo)/16686(Jaeger) → `/loki/api/v1/labels` `/api/traces` 未授权 → 日志全量检索(含请求体/错误堆栈/凭据)+分布式链路(含请求参数) | 日志+链路中的敏感数据 |
| A-45.5 | ELK/OpenSearch Dashboards | 5601(Kibana)/9200(ES) → `.kibana` 索引 / dashboards / Dev Tools 控制台未授权 / 历史原型链 RVE / saved objects 中 SQL/查询泄露 | 全量日志+查询历史 |
| A-45.6 | Telegraf/InfluxDB | 8086(InfluxDB v2)/8186 → `_meta` 查询 / InfluxDB v1 默认无认证 / `SHOW DATABASES` / Telegraf inputs 配置泄露内部 endpoint | 时序数据(含系统指标) |
| A-45.7 | Datadog/NewRelic/Dynatrace | API Key `DD_API_KEY`/`NRIA_LICENSE_KEY` 泄露(grep/Git/Wayback) / `datadoghq.com` integration 配置 → 通过 API 拉取所有 metrics/logs | SaaS 监控=全量遥测数据 |
| A-45.8 | OpenTelemetry Collector | 4317(gRPC OTLP)/4318(HTTP OTLP)/8888(metrics) → 暴露可注入虚假遥测/读取内部 span / 采集器配置暴露下游 exporter(含凭据) | 遥测投毒面+下游清单 |
| A-45.9 | 日志聚合/管道 | Fluentd/Fluent Bit `24224`/Vector `8686` / Kafka 日志 topic → 无认证消费日志流(含 PII/密钥) / 配置中 `password` 字段明文 | 实时日志流+管道凭据 |
| A-45.10 | APM/RUM 公开 | Sentry DSN / Elastic APM `/intake/v2/events` / RUM SDK 中 `rumEnabled`+真实 backend URL → 错误堆栈/Source Map/用户会话 | 前端错误+源码映射泄露 |
| A-45.11 | 告警/On-Call 系统 | PagerDuty/Opsgenie integration key 泄露 / Grafana OnCall `8080` / Uptime Kuma `3001` 默认 → 触发伪造告警(疲劳攻击)/查看值班表 | 值班人员信息+告警注入面 |
| A-45.12 | 配置中心联动 | 监控规则常引用配置中心(Nacos 8848/Apollo 8070/Consul 8500)中的 endpoint → 反向定位配置中心 → 配置中心未授权=拿全部服务配置(含 DB 密码) | 配置中心入口+全量配置 |

---

---

**维度 46：BGP/路由情报侦察（网络层控制面）**

> **路由层是被忽略的控制面：BGP 劫持/路由泄漏/RPKI 缺失可以让流量被中途接管，或暴露目标网络的拓扑与上游关系。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-46.1 | RPKI/ROA 状态 | ripe.rpki-client / Cloudflare RPKI 检查目标前缀 ROA 是否签发、 maxLength | 路由劫持可行性（无ROA=高风险） |
| A-46.2 | 路由泄漏历史 | BGPStream / RIPE RIS 历史 update 中目标前缀的异常 origin 变更 | 曾发生过的劫持/配置事故 |
| A-46.3 | 上游/对等链 | bgp.he.net AS path 分析 → transit 供应商与 peering 关系 | 流量经过的网络（中间人面） |
| A-46.4 | 子前缀发起 | 目标前缀是否可被更长前缀覆盖（未做 RPKI 过滤的 ISP） | 子前缀劫持攻击面 |
| A-46.5 | IRR 对象 | whois 查目标 AS/route 对象的 admin-c/tech-c 邮箱 | 网络运维联系人（社工面） |

---

**维度 47：泄露情报聚合侦察（breach-intel）**

> **凭据泄露是 RCE 之前的捷径：历史泄露库中的目标邮箱/密码/API key 可直接转化为初始访问。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-47.1 | 域名泄露检索 | DeHashed/Hunter/IntelligenceX 搜 `@grz.gov.zm` 凭据对 | 可只读验证的凭据对 |
| A-47.2 | paste/stealer 日志 | lst paste / infostealer 日志中目标域名与内网 URL | 明文凭据+内网拓扑 |
| A-47.3 | 现有 key 识别 | 搜泄露库中的 `AKIA`/`sk-`/`ghp_`/JWT，与目标域名关联 | 云/SaaS/代码托管 key |
| A-47.4 | 密码规律 | 已泄露密码样本归纳目标密码策略（季节词/公司词根） | 爆破字典定制 |
| A-47.5 | 员工账号清单 | 泄露库导出的邮箱清单去重 | 凭据喷射目标集（配合A-16） |

---

**维度 48：设备与流量指纹侦察（device-flow）**

> **从流量侧（VPN 配置、邮件头、HTTP 指纹、协议 banner）反推安全设备型号版本——设备指纹 = CVE 匹配入口。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-48.1 | 邮件头设备指纹 | 外发邮件 X-Mailer/Received 链 → 邮件安全网关/UTM 型号 | 邮件基础设施 CVE 面 |
| A-48.2 | TLS JA3/JA4 | 采集目标 JA3 指纹 → 识别 LB/WAF/代理（Cloudflare/Akamai/F5） | WAF 型号与绕过情报 |
| A-48.3 | HTTP 服务器 banner 精修 | `Server`/`X-Powered-By`/错误页特征/默认页 → 精确到小版本 | 版本级漏洞匹配 |
| A-48.4 | VPN/防火墙家族 | AnyConnect/GlobalProtect/SonicWall webvpn 特征路径与证书 CN | 边界设备 CVE 面 |
| A-48.5 | 流量时序特征 | 主动探测响应时序/keepalive 行为 → 判定是否存在透明代理 | 透明代理/WAF 存在性 |

---

**维度 49：CI/CD 与 GitHub Actions 侦察（github-actions）**

> **流水线是供应链 RCE 富矿：workflows 可被 fork PR 触发、runner 出网、secrets 注入点泄露。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-49.1 | 公开仓库 workflows | GitHub/GitLab 搜 org:grzgov OR grz.gov.zm → 读 `.github/workflows/*` | 流水线逻辑+secrets 引用名 |
| A-49.2 | runner 出网验证 | workflow 中 checkout/pull_request_target 误用 → 可注入执行面 | CI RCE 面 |
| A-49.3 | 部署凭据 | workflow/env 中硬编码 token、云凭据、registry 密码 | 直接凭据 |
| A-49.4 | 包注册表 | npm/PyPI/docker org 是否可抢占（squatting） | 供应链投毒面 |
| A-49.5 | Runner 自托管 | self-hosted runner 标签与注册 token 泄露 | 内网执行面 |

---

**维度 50：GraphQL 内省与深探（graphql-introspect）**

> **GraphQL 内省开关 = 全量 schema 白送；深度嵌套查询 = DoS/数据批量导出面（注意：仅低频验证，禁止压测性查询）。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-50.1 | 内省开关 | POST `{"query":"{__schema{types{name,fields{name}}}}"}` → 200=全 schema | 全量 API 资产图 |
| A-50.2 | 鉴权差异 | introspection 未认证 vs 已认证返回差异 → 权限模型 | 越权入口 |
| A-50.3 | 危险 resolver | schema 中 search/update/mutation 命名 → IDOR/BOLA 候选 | 打击目标清单 |
| A-50.4 | 批量导出 | 单查询多实体嵌套拉取（单请求全量） → 数据泄露验证（一次即止） | 批量数据导出面 |
| A-50.5 | 订阅端点 | graphql-ws / subscriptions → 未授权事件监听 | 实时数据窃听面 |

---

**维度 51：HTTP 参数走私/HPP（http-hpp）**

> **CL.TE/TE.CL 歧义与参数重复是缓存投毒/凭据劫持/WAF 绕过的经典入口（低频单次验证，禁止持续压测）。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-51.1 | CL.TE/TE.CL 探测 | 单次构造双头请求看 400/超时差异 → 前后端解析不一致 | 请求走私入口 |
| A-51.2 | HPP 注入 | `?id=1&id=2` 各参数位置重复 → 后端取值优先级差异 | 绕过/覆盖注入面 |
| A-51.3 | 缓存键歧义 | X-Forwarded-Host/自定义头是否进缓存键 → 缓存投毒 | 缓存投毒面 |
| A-51.4 | Transfer-Encoding 混淆 | `TE: chunked` + 空格/Tab 变体绕 WAF | WAF 绕过技术 |
| A-51.5 | 路径参数 | `;` `/..;/` URL 编码变体 → 路径规范化差异 | 访问控制绕过 |

---

**维度 52：JWT 算法混淆与密钥面（jwt-confusion）**

> **none/HS256 混用/JWKS 注入是 token 伪造的经典 RCE 前置（与维度43 IdP 联动）。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-52.1 | alg=none | 去签名改 none 重放 → 接受=认证绕过 | 直接伪造 token |
| A-52.2 | RS256→HS256 | 用公钥当 HMAC 密钥签名 → 接受=伪造任意身份 | 垂直越权 |
| A-52.3 | JWKS 注入 | `jku`/`kid`/`x5u` 指向可控 URL → 服务器拉取我方公钥 | 任意身份伪造 |
| A-52.4 | 弱密钥 | 公开字典/证书 CN 当 secret 爆破 HS256（低频） | 密钥捕获 |
| A-52.5 | kid 路径穿越 | kid=`../../dev/null` 空签名绕过 | 认证绕过 |

---

**维度 53：Mass Assignment 面（mass-assignment）**

> **对象绑定未过滤白名单 = role/is_admin 绑定提权，是 API RCE 链的常见一环。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-53.1 | 注册/更新字段枚举 | 正常请求抓 body → 注入 `role`/`is_admin`/`verified` 观察是否落库 | 越权字段清单 |
| A-53.2 | 批量端点 | POST 批量创建/更新接口是否接受整对象 | 批量提权面 |
| A-53.3 | 属性名探测 | snake/camel/带下划线变体逐个试（小字典，逐次验证） | 隐藏可写字段 |
| A-53.4 | 关联对象绑定 | 注入 `user_id`/`org_id` 改归属 → 水平越权 | IDOR/归属篡改 |
| A-53.5 | JSON 深层绑定 | 嵌套对象 `{"user":{"admin":true}}` 绑定验证 | 深层提权 |

---

**维度 54：Wayback 深度历史挖掘（wayback-deep）**

> **历史快照是"已消失但可能仍活着"的接口/后台/密钥的最大来源（配合维度17做增量，本维度专挖深链与敏感文件）。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-54.1 | 全量 URL 聚合 | CDX API 全量分页 + wildcards → 历史 URL 大全（含已下线） | 历史攻击面清单 |
| A-54.2 | 敏感文件快照 | 历史 `/.git` `/.env` `/backup` `/phpinfo` 快照 → 现仍存活验证 | 高危文件复活面 |
| A-54.3 | 历史参数与密钥 | URL 中 token/key/session 参数 → 提取去重 | 泄露凭据 |
| A-54.4 | 已下线后台 | 历史 `/admin` `/wp-admin`/管理路径 → 现存性探活 | 隐藏入口 |
| A-54.5 | 历史 JS/API | 快照中 JS bundle 的旧 API 路径 → 后端未同步下线 | 未鉴权旧接口 |

---

**维度 55：WebSocket 深度侦察（websocket-deep）**

> **WS 常绕过 WAF 与同源检查，是实时数据窃听与指令注入的旁路。**

| # | 操作 | 具体方法 | 产出 |
|---|------|---------|------|
| A-55.1 | WS 端点发现 | JS/HTML/流量中 `ws://`/`wss://`/`new WebSocket` 提取 + 常见路径探测 | WS 资产清单 |
| A-55.2 | 握手鉴权 | 升级请求带/不带 cookie/token → 未鉴权即连 | 未授权接入面 |
| A-55.3 | 消息鉴权 | 连接后发订阅/指令消息 → 越权读写验证（低频单次） | 实时数据/指令注入面 |
| A-55.4 | 跨站 WS 劫持 | Origin 校验缺失 + 凭据自动携带 → CSRF 式劫持 | 会话劫持面 |
| A-55.5 | 协议走私 | subprotocol/消息分片解析差异（单次验证） | WAF/网关绕过 |


---

**维度 32：资产整合与攻击路径规划**

| # | 操作 | 产出 |
|---|------|------|
| A-32.1 | 去重+关联 | 所有发现去重，建立资产关系图（共享后端/DB/认证/部署环境/Analytics ID的资产归组） |
| A-32.2 | 攻击面评分 | 每资产：暴露度(端口/认证缺失/WAF弱) × 价值(数据敏感度/权限) × 防御弱度 → 综合分 |
| A-32.3 | 攻击路径规划 | 画出2-3条最可能到达致命级的完整路径（起点→中间步骤→目标） |
| A-32.4 | 防御规避策略 | 基于维度13防御画像+维度26 TLS分析，为每条攻击路径预设绕过方案 |
| A-32.5 | 默认凭据预排 | 基于维度30，列出所有识别技术栈的默认凭据尝试清单（Phase B 第一件事） |
| A-32.6 | 供应链路径 | 基于维度9，画出供应链攻击迂回路径：外包商→共享代码→目标 / MSP→管理权限→目标 |
| A-32.7 | 优先级最终排序 | 综合所有维度信息，最终决定攻击顺序 |
| A-32.8 | 输出 recon_results.md | 按§1.9 Phase 4格式输出完整资产全景图+关系图+攻击路径+默认凭据清单+供应链图 |

---

**维度 33：动态目标监控 — 目标是活的，不是静态快照**

> **致命错误：把目标当作静态照片来侦察。目标每时每刻都在变——新功能上线、旧服务下架、开发者推代码、运维变更配置、临时环境启停。持续监控 = 捕捉那些只存在数分钟/数小时的暴露窗口。**

##### 33A：为什么动态监控是必需的

```
一个典型场景：
- 开发者推了新代码，忘记删除 debug endpoint → 在线 2 小时后被发现并修复
- 运维做迁移，新服务器短暂开放管理端口 → 3 小时后关闭
- QA 在生产环境部署了测试版本 → 持续到下一个工作日才回滚
- 新功能灰度发布，特定条件才触发 → 只在特定时段/特定用户组可见
- SSL 证书到期更新时短暂配置错误 → 数十分钟窗口
- 自动化部署工具故障，意外暴露中间状态 → 不确定时长

如果你只做一次性快照式侦察，这些全部会错过。
```

##### 33B：实时/准实时监控（攻击窗口捕捉）

| # | 监控维度 | 方法 | 捕捉什么 |
|---|---------|------|---------|
| A-33.1 | **证书透明度实时流** | CertStream(`certstream-server`) / crt.sh RSS → 实时接收目标新签证书 | 新子域名上线(证书签发=即将启用) |
| A-33.2 | **DNS变更监控** | 定期查询(每1-6小时)所有已知子域名的DNS记录 → 比对变化 | IP变更(迁移)/新CNAME(新服务)/记录删除(可能接管) |
| A-33.3 | **端口状态监控** | 关键IP的端口扫描定期执行(每日) → 比对新开放/关闭的端口 | 临时开放的管理端口/新服务上线/服务下架 |
| A-33.4 | **HTTP响应变更** | 对关键URL做指纹(title+headers+body hash) → 定期比对 | 版本升级/新功能/配置变更/框架替换 |
| A-33.5 | **JS��件变更监控** | 定期下载主要JS bundle → diff → 新增端点/移除安全检查/新功能/新配置 | 新API端点/安全降级/Feature Flag变化 |
| A-33.6 | **GitHub/GitLab活动** | watch目标的public repo → 新commit/PR/Issue/Release | 代码变更(新功能/修复=曾有漏洞) |
| A-33.7 | **APP版本更新** | Google Play/App Store版本变化 + APKPure自动下载新版 | 新功能/新接口/安全修复(暗示旧版有漏洞) |
| A-33.8 | **空间引擎增量** | 定期FOFA/Shodan查询 → 比对新增资产 | 新上线的服务器/服务(可能配置未加固) |

##### 33C：变更事件的攻击价值评估

| # | 变更类型 | 攻击意义 | 优先级 |
|---|---------|---------|--------|
| A-33.9 | **新证书签发** | 新服务即将上线 → 最初几小时通常未完全加固 | 极高(时间窗口短) |
| A-33.10 | **DNS记录删除/变更** | CNAME指向不存在 → 立即检查域名接管 | 极高(可能被他人抢注) |
| A-33.11 | **新端口开放** | 新服务/临时调试端口 → 立即指纹+默认凭据+漏洞检查 | 高(可能很快关闭) |
| A-33.12 | **JS bundle变更** | 新端点/新功能 → 可能未完成安全审计就上线 | 高(新代码bug密度最高) |
| A-33.13 | **APP新版本** | 新功能/新接口 → 可能客户端先于服务端加固 | 高 |
| A-33.14 | **响应头变更** | 框架升级/CDN变更/WAF变更 → 安全配置可能有间隙 | 中高 |
| A-33.15 | **证书即将过期** | 续期过程中可能短暂配置错误/降级为HTTP | 中(需要timing) |
| A-33.16 | **维护时间窗口** | 公告的维护时间 → 可能关闭WAF/降级安全检查方便运维 | 中(如果发现维护公告) |

##### 33D：目标生命周期阶段判断

> **目标在不同生命周期阶段，安全态势完全不同。判断当前阶段 = 选择最有效的攻击策略。**

| # | 阶段特征 | 如何判断 | 攻击策略 |
|---|---------|---------|---------|
| A-33.17 | **初创/快速迭代期** | 频繁部署(每天多次)/大量beta标记/MVP级功能/少量员工 | 几乎没有安全审计，所有接口都值得测，重点找IDOR和认证缺陷 |
| A-33.18 | **成长/扩张期** | 新功能持续上线/开始有不同环境(staging/prod)/团队扩展 | 新旧接口权限不一致、环境间配置差异、第三方集成配置错误 |
| A-33.19 | **稳定/维护期** | 更新频率低/技术栈较旧/招聘减少 | 旧漏洞无人修、依赖过时、维护疏忽、可能外包维护 |
| A-33.20 | **迁移/重构期** | 新旧系统并行/v1和v2同时在线/CDN/云迁移中 | 旧系统安全策略不再更新但仍在线、迁移间隙配置混乱 |
| A-33.21 | **衰退/被遗忘期** | 网站无更新/SSL过期/DNS MX指向失效/备案信息过期 | 完全无人维护=所有历史漏洞+无响应=可长期驻留 |

##### 33E：时间节点利用（什么时候目标最脆弱？）

| # | 时间节点 | 原因 | 操作 |
|---|---------|------|------|
| A-33.22 | **大促/活动前** | 为保证可用性，可能放宽安全限制(关闭WAF规则/提升Rate Limit) | 活动期间测试 |
| A-33.23 | **凌晨/非工作时间** | 安全团队不在线，告警响应慢，测试更大胆 | 利用时间差 |
| A-33.24 | **季度末/财年末** | 运维冻结(不做变更)=也不修漏洞 + 赶deadline上线未审计功能 | 积累漏洞窗口 |
| A-33.25 | **节假日** | 人员最少，响应最慢，临时值班人员权限可能过大 | 长假期间操作 |
| A-33.26 | **安全事件后** | 刚修完一个漏洞 → 注意力集中在已修的方向 → 其他方向防御真空 | 事件后测试非相关方向 |
| A-33.27 | **团队变动期** | 核心安全人员离职/团队调整 → 知识断层 → 安全策略执行下降 | 监控LinkedIn变动 |

##### 33F：灰度/AB测试/Feature Flag 发现

> **很多功能不是对所有人可见——它们被Feature Flag控制，只对特定用户/区域/百分比开放。这些隐藏功能通常安全测试不完整。**

| # | 操作 | 方法 | 产出 |
|---|------|------|------|
| A-33.28 | **前端Flag提取** | JS中搜索`featureFlag`/`isEnabled`/`experiment`/`variant`/`abTest`/`rollout` | 所有Feature Flag名称+条件 |
| A-33.29 | **Flag强制启用** | 修改localStorage/Cookie/请求头/URL参数 中的flag值 → 触发隐藏功能 | 未发布功能(未经完整安全审计) |
| A-33.30 | **不同用户组对比** | 新用户/老用户/付费/免费/不同地区 → 对比功能差异+API响应差异 | 灰度中的新功能 |
| A-33.31 | **API版本并行** | 同时测试`/v1/`和`/v2/`和`/beta/`和`/canary/` → 哪些有差异？ | 灰度API(安全策略可能不同步) |
| A-33.32 | **请求头触发** | 特殊header如`X-Feature-Flag: true`/`X-Debug: 1`/`X-Canary: always` | 运维/开发用的隐藏开关 |

---

**Phase A 自检（全部通过才进入 B）：**
- [ ] 维度1-45每个维度都有明确产出（不是"做了"，是"有具体产出文件/数据"）？
- [ ] 子域名来源 ≥ 3个独立渠道(crt.sh+subfinder+FOFA至少)？交叉验证了？模式预测做了？
- [ ] 端口扫描覆盖了全端口？非HTTP服务(Redis/ES/MongoDB/gRPC)都检测了(维度12)？
- [ ] 空间引擎至少 FOFA+Shodan 交叉？高级指纹16项(4B)全走了？Favicon/网页结构/Title/Body/JS/CSS/href/响应头/Cookie/SSL/端口组合/Banner/ICP/JARM/BodyHash？
- [ ] CDN绕过尝试了？IPv6直连试了？源站IP结论明确？
- [ ] JS深度分析做了(维度17)？不是只grep URL，路由/权限/隐藏功能/Feature Flag都分析了？
- [ ] 输入向量完整清单建了(维度18)？不只是URL参数，Header/Cookie/文件名/JSON键 都列出了？
- [ ] API Schema从多源重建了(维度19)？前端+APK+文档+Wayback 对比找隐藏接口了？
- [ ] 泄露检查覆盖了21项(维度8)？Git/env/备份/API文档/调试端点/K8s/Docker/Prometheus/phpinfo/Firebase/Webpack/Sentry/GraphQL/HeapDump 全查了？
- [ ] Google Dorks 20种模式都跑了(维度16)？含重定向/WSDL/CMS/调试/内部文档模式？
- [ ] 历史维度5项全覆盖了(维度6)？Wayback URL+内容对比+旧版本API+历史端口+旧APK？
- [ ] 邮件基础设施分析了(维度11)？SPF/DKIM/DMARC/SMTP枚举/邮件头 结论明确？
- [ ] 防御层画像完成了(维度13)？WAF精确规则/Rate Limit阈值/封禁策略/验证码/安全头 全摸清了？
- [ ] 状态模型理解了(维度14)？会话机制/Token结构/权限模型/多租户/状态转换 结论明确？
- [ ] 认证流程完整映射了(维度21)？注册/登录/重置/OAuth/MFA/API认证/服务间 每条流都画了？
- [ ] 错误信息系统收集了(维度22)？10种触发方式都试了？
- [ ] 云基础设施ID提取了(维度23)？Account ID/Project ID/Tenant ID 结论明确？
- [ ] OOB基础设施就绪(维度15)？DNS+HTTP回调验证可用？代理池OK？多账号注册了？
- [ ] 第三方密钥全归类+CVE清单建好了(维度9)？
- [ ] 移动端(如有APK)34项全完成(含Native/网络安全配置/WebView/SDK/Root检测/Flutter/RN/IPC/动态加载/多渠道/签名方案)？
- [ ] **种子扩展完成且收敛？** 每个新域名/IP/密钥/组织名都递归走了完整流程？
- [ ] Analytics/Tracking ID关联做了(维度25)？发现了基础方法找不到的关联资产？
- [ ] TLS/加密协议分析了(维度26)？弱密码套件/降级攻击可行性结论明确？
- [ ] 内容/结构分析了(维度27)？表单/重定向链/元数据/security.txt/App Links 都检查了？
- [ ] 行为指纹分析了(维度28)？负载均衡/缓存行为/地域差异/UA差异 都测了？
- [ ] 公开安全情报收集了(维度29全14项)？CVE历史/Bug Bounty报告/技术博客/会议演讲/暗网泄露/安全厂商报告/开源贡献/审计报告？
- [ ] 默认凭据清单建好了(维度30)？每个识别的技术栈都有对应默认凭据待测？
- [ ] 高级子域名技术用了(维度31)？ASN反向DNS/CORS泄露/CSP白名单/词表进化？
- [ ] 资产全景图+关系图+攻击路径+防御规避策略+默认凭据清单 全部输出了？
- [ ] 至少3个不同类型高价值攻击方向已识别？路径可行性有初步评估？
- [ ] 供应链深度侦察完成了(维度9全27项)？开发商/维护方/MSP/外包商识别了？共享代码/共享凭据风险评估了？
- [ ] 动态监控策略建立了(维度33)？证书流/DNS变更/端口变化/JS diff/APP更新 至少有计划？
- [ ] 目标生命周期阶段判断了？当前处于什么阶段？对应的攻击策略选对了？
- [ ] Feature Flag/灰度发现做了？前端flag提取+强制启用+不同用户组对比？
- [ ] 云资产深度枚举完成了(维度34全15项)？S3/Lambda/API Gateway/IAM/CloudFront/ECS/跨区域/多账号 全覆盖？
- [ ] 容器/K8s/微服务侦察做了(维度35全12项)？etcd/kubelet/Docker API/服务网格/Helm/镜像仓库 都探测了？
- [ ] API高级发现做了(维度36全10项)？gRPC/Protobuf/SOAP/WebSocket/GraphQL订阅/JSON-RPC 全协议覆盖？
- [ ] 暗网/地下情报检索了(维度37)？凭据泄露库/Telegram/Stealer Logs/勒索站/IAB 都查了？
- [ ] 第三方SaaS集成枚举了(维度38)？Slack Webhook/Sentry/CI外部/支付/CDN管理面板/OAuth集成？
- [ ] 物理/网络拓扑侦察了(维度39)？BGP/ASN/数据中心/Anycast/WiFi/分支机构？
- [ ] 社工面情报收集了(维度40)？邮箱格式/关键人员/技术偏好/组织架构/安全意识水平？
- [ ] AI/LLM 资产侦察做了(维度41全12项)？推理服务/向量库/Agent网关/模型权重/Prompt泄露/API Key全链路 都探测了？
- [ ] 数据存储与分析平台侦察了(维度42全12项)？ClickHouse/Doris/Trino/Druid/ES/MinIO/Kafka/BI工具/Airflow 都枚举了？
- [ ] IdP/目录服务专项做了(维度43全12项)？Keycloak/Okta/OAuth/SAML/SCIM/JWT/AD/AD CS/MFA旁路/机器身份 都分析了？
- [ ] VPN/远程访问入口侦察了(维度44全12项)？SSL VPN设备指纹/Ivanti/Fortinet/Pulse/Cisco/Citrix/PAN-OS/ZTNA/堡垒机/RDP-SSH 都查了？
- [ ] 监控/可观测性栈侦察了(维度45全12项)？Prometheus/Grafana/Alertmanager/Loki-Jaeger/ELK/InfluxDB/Datadog/OTel/配置中心联动 都探测了？
- [ ] 没有任何一个维度被静默跳过？（不适用的必须标注原因）
