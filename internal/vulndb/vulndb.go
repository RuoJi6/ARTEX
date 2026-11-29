// Package vulndb 是离线候选漏洞库的只读查询层（阶段 B3）。
//
// 数据来源是 data/vulndb/（采集/维护在那边），但**查询走内嵌副本**：
// data/ 是运行时工作区（跟着任务、备份、用户改动走），工具必须在任何部署形态下都能
// 回答"这个版本有没有候选洞"，所以把数据复制一份进 internal/vulndb/data 编进二进制。
// 两份会漂移——vulndb_test.go 的 TestEmbeddedDataMatchesRepository 逐字节比对，
// 谁改了 data/vulndb 忘了同步，测试直接失败。
//
// 设计红线（README §覆盖率自检）：查不到就必须显式说查不到。
// product_not_indexed / branch_not_indexed 绝不能被压成空数组或 version_unaffected
// —— 静默空结果会被 planner 误读成"没洞"，是假阴性的主要来源。
package vulndb

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
)

//go:embed data
var dataFS embed.FS

// CoverageNote 是 lookup 的覆盖率结论。前三个是"有结论"，后两个是"没结论、
// 必须让上层看见缺口"。
const (
	// CoverageCandidate 表示版本落在某条已收录 CVE 的受影响区间内。
	CoverageCandidate = "candidate"
	// CoverageVersionUnaffected 表示该分支的修复线全部低于当前版本（无已收录候选）。
	CoverageVersionUnaffected = "version_unaffected"
	// CoverageProductNotIndexed 表示产品没入库。必须显式返回，不许静默空。
	CoverageProductNotIndexed = "product_not_indexed"
	// CoverageBranchNotIndexed 表示产品在库、但这个版本分支没有修复线数据
	// （如 PHP 8.1/8.0/7.x）。必须显式返回——返回 version_unaffected 会把老版本
	// 静默豁免。
	CoverageBranchNotIndexed = "branch_not_indexed"
	// CoverageUnparsableVersion 表示版本号解析不出来。
	CoverageUnparsableVersion = "unparsable_version"
)

// MaxMatches 是一次最多返回的候选条数（概览与工具返回都要控体积）。
const MaxMatches = 6

// ErrProductRequired 表示调用方没给产品名。
var ErrProductRequired = errors.New("lookup_vuln 需要 product（产品名或别名）")

// Result 是一次 lookup 的完整回答。字段全部带 json tag，直接作为工具返回体。
type Result struct {
	Product         string   `json:"product"`
	Version         string   `json:"version"`
	Branch          string   `json:"branch,omitempty"`
	Layer           string   `json:"layer,omitempty"` // os|runtime|app
	CoverageNote    string   `json:"coverage_note"`
	Matched         []Match  `json:"matched"`
	MatchedTotal    int      `json:"matched_total,omitempty"` // 截断前的命中总数
	TrackedBranches []string `json:"tracked_branches,omitempty"`
	IndexedProducts []string `json:"indexed_products,omitempty"` // product_not_indexed 时告诉模型库里有啥
	Note            string   `json:"note,omitempty"`
}

// Match 是一条命中的候选漏洞。刻意只带"判定依据 + 验证线索"这些元数据，
// 不带宽泛的利用细节——worker 要据此**定向验证**，不是照抄 payload。
type Match struct {
	ID             string `json:"id"`
	Title          string `json:"title"`
	Impact         string `json:"impact"` // 落在攻击面 vuln_class 闭集内
	AuthRequired   bool   `json:"auth_required"`
	CheckAvailable string `json:"check_available"` // template|semi|none
	Template       string `json:"template,omitempty"`
	Destructive    bool   `json:"destructive"`
	FixedIn        string `json:"fixed_in"`
	DataConfidence string `json:"data_confidence,omitempty"`
	CheckHint      string `json:"check_hint,omitempty"`
}

// --- 数据文件结构（对应 data/vulndb/README.md 的 schema） ---

type indexFile struct {
	Schema   int                    `json:"schema"`
	Products map[string]productMeta `json:"products"`
}

type productMeta struct {
	File      string   `json:"file"`
	Layer     string   `json:"layer"`
	Vendor    string   `json:"vendor"`
	Aliases   []string `json:"aliases"`
	CVEs      int      `json:"cves"`
	HasMatrix bool     `json:"has_matrix"`
}

type branchFix struct {
	FixedIn string `json:"fixed_in"`
}

type productFile struct {
	Schema          int                  `json:"schema"`
	Product         string               `json:"product"`
	Layer           string               `json:"layer"`
	Vendor          string               `json:"vendor"`
	Aliases         []string             `json:"aliases"`
	VersionMatrix   map[string]branchFix `json:"version_matrix"`
	TrackedBranches []string             `json:"tracked_branches"`
	UntrackedNote   string               `json:"untracked_branches_note"`
	CVEs            []cveEntry           `json:"cves"`
	Batch           map[string]any       `json:"batch"`
}

type cveEntry struct {
	ID             string            `json:"id"`
	Title          string            `json:"title"`
	Layer          string            `json:"layer"`
	Affected       string            `json:"affected"`
	FixedIn        map[string]string `json:"fixed_in"`
	CVSS           map[string]any    `json:"cvss"`
	AuthRequired   bool              `json:"auth_required"`
	Impact         string            `json:"impact"`
	DataConfidence string            `json:"data_confidence"`
	Preconditions  []string          `json:"preconditions"`
	CheckAvailable string            `json:"check_available"`
	Template       string            `json:"template"`
	Destructive    bool              `json:"destructive"`
	CheckHint      string            `json:"check_hint"`
	Refs           []string          `json:"refs"`
	FirstSeen      string            `json:"first_seen"`
}

// --- 加载（索引一次，产品文件按需 + 缓存） ---

var (
	indexOnce sync.Once
	indexData indexFile
	indexErr  error

	productMu sync.Mutex
	productCa = map[string]*productFile{} // product key → 已解析的产品文件
)

func loadIndex() (indexFile, error) {
	indexOnce.Do(func() {
		raw, err := dataFS.ReadFile("data/index.json")
		if err != nil {
			indexErr = fmt.Errorf("读内嵌 index.json: %w", err)
			return
		}
		if err := json.Unmarshal(raw, &indexData); err != nil {
			indexErr = fmt.Errorf("解析内嵌 index.json: %w", err)
		}
	})
	return indexData, indexErr
}

func loadProduct(product string) (*productFile, error) {
	index, err := loadIndex()
	if err != nil {
		return nil, err
	}
	productMu.Lock()
	defer productMu.Unlock()
	if pf, ok := productCa[product]; ok {
		return pf, nil
	}
	meta, ok := index.Products[product]
	if !ok {
		return nil, fmt.Errorf("产品 %q 不在索引里", product)
	}
	raw, err := dataFS.ReadFile("data/" + meta.File)
	if err != nil {
		return nil, fmt.Errorf("读内嵌 %s: %w", meta.File, err)
	}
	var pf productFile
	if err := json.Unmarshal(raw, &pf); err != nil {
		return nil, fmt.Errorf("解析内嵌 %s: %w", meta.File, err)
	}
	productCa[product] = &pf
	return &pf, nil
}

// indexedProducts 列出库里已收录的产品名（升序，供 product_not_indexed 的回答里
// 告诉模型"库里到底有什么"，而不是让它继续瞎猜）。
func indexedProducts() []string {
	index, err := loadIndex()
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(index.Products))
	for name := range index.Products {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// resolve 把产品名或别名解析成索引里的产品 key（大小写、首尾空白不敏感）。
func resolve(name string) (string, bool) {
	index, err := loadIndex()
	if err != nil {
		return "", false
	}
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" {
		return "", false
	}
	for product, meta := range index.Products {
		if key == strings.ToLower(product) {
			return product, true
		}
		for _, alias := range meta.Aliases {
			if key == strings.ToLower(strings.TrimSpace(alias)) {
				return product, true
			}
		}
	}
	return "", false
}

// --- 版本解析与比较 ---

var versionRe = regexp.MustCompile(`^v?(\d+)\.(\d+)(?:\.(\d+))?(.*)$`)

// parseVersion 把 "8.3.12" / "8.3.12-nts" / "v8.3" 解析成 [major,minor,patch]。
// 只给两段时补丁位补 0（"8.3" → 8.3.0）：响应头里写两段很常见，按 0 处理会得出
// "受影响"，这是不会产生假阴性的方向（缺信息时宁可多报一条候选，不可静默豁免）。
func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	m := versionRe.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return out, false
	}
	for i := 0; i < 3; i++ {
		if m[i+1] == "" {
			out[i] = 0
			continue
		}
		n, err := parseInt(m[i+1])
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// parseInt 只处理非负十进制（版本号不会有别的形状）。
func parseInt(s string) (int, error) {
	if s == "" {
		return 0, errors.New("空数字")
	}
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("非数字: %q", s)
		}
		n = n*10 + int(r-'0')
		if n > 1<<30 {
			return 0, errors.New("版本号过大")
		}
	}
	return n, nil
}

// lessVer 报告 a < b（逐段字典序，与 Python 参考实现的 tuple 比较等价）。
func lessVer(a, b [3]int) bool {
	for i := 0; i < 3; i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// trackedBranches 返回该产品已建立修复线的分支（优先文件里的 tracked_branches，
// 缺了就按 version_matrix 的键升序兜底）。
func trackedBranches(pf *productFile) []string {
	if len(pf.TrackedBranches) > 0 {
		out := append([]string(nil), pf.TrackedBranches...)
		sort.Strings(out)
		return out
	}
	out := make([]string, 0, len(pf.VersionMatrix))
	for b := range pf.VersionMatrix {
		out = append(out, b)
	}
	sort.Strings(out)
	return out
}

// fixedLine 把该分支的修复线拼成一行，供 version_unaffected 的说明用。
func fixedLine(pf *productFile) string {
	branches := trackedBranches(pf)
	parts := make([]string, 0, len(branches))
	for _, b := range branches {
		if fix, ok := pf.VersionMatrix[b]; ok && fix.FixedIn != "" {
			parts = append(parts, b+"→"+fix.FixedIn)
		}
	}
	return strings.Join(parts, " / ")
}

// --- 查询 ---

// Lookup 回答"product version 有没有已收录的候选漏洞"。
// 返回 error 只在**内嵌数据损坏**这类程序性故障时发生；正常业务结果（包括
// 产品未入库、分支未跟踪）一律是 (Result, nil)，靠 coverage_note 表达。
func Lookup(product, version string) (Result, error) {
	requested := strings.TrimSpace(product)
	if requested == "" {
		return Result{}, ErrProductRequired
	}
	name, ok := resolve(requested)
	if !ok {
		return Result{
			Product:         requested,
			Version:         strings.TrimSpace(version),
			CoverageNote:    CoverageProductNotIndexed,
			Matched:         []Match{},
			IndexedProducts: indexedProducts(),
			Note:            "该产品未收录进离线库：不要据此判断为'没有漏洞'，改为按已知机理实测（版本之外的逻辑漏洞/配置/鉴权问题仍要验），或按 README 的采集规则补数据。",
		}, nil
	}
	pf, err := loadProduct(name)
	if err != nil {
		return Result{}, err
	}
	res := Result{
		Product:         name,
		Version:         strings.TrimSpace(version),
		Layer:           pf.Layer,
		Matched:         []Match{},
		TrackedBranches: trackedBranches(pf),
	}
	ver, ok := parseVersion(res.Version)
	if !ok {
		res.CoverageNote = CoverageUnparsableVersion
		res.Note = "版本号解析不出来（要形如 8.3.12，两段 8.3 也接受）；先把版本读准再查，别把 unparsable 当成 unaffected。"
		return res, nil
	}
	branch := fmt.Sprintf("%d.%d", ver[0], ver[1])
	res.Branch = branch
	// 未跟踪分支必须显式报缺口。返回 version_unaffected 会把整个老分支静默豁免。
	if _, tracked := pf.VersionMatrix[branch]; !tracked {
		res.CoverageNote = CoverageBranchNotIndexed
		if pf.UntrackedNote != "" {
			res.Note = pf.UntrackedNote
		} else {
			res.Note = "该版本分支没有修复线数据：不能判定为不受影响，需要人工核对该分支的公告。"
		}
		return res, nil
	}

	matched := make([]Match, 0, len(pf.CVEs))
	for _, c := range pf.CVEs {
		fixed, ok := c.FixedIn[branch]
		if !ok || strings.TrimSpace(fixed) == "" {
			continue // 该分支没有修复线信息：跳过，不误判为受影响也不误判为安全
		}
		fv, ok := parseVersion(fixed)
		if !ok {
			continue
		}
		if lessVer(ver, fv) {
			matched = append(matched, Match{
				ID:             c.ID,
				Title:          c.Title,
				Impact:         c.Impact,
				AuthRequired:   c.AuthRequired,
				CheckAvailable: c.CheckAvailable,
				Template:       c.Template,
				Destructive:    c.Destructive,
				FixedIn:        fixed,
				DataConfidence: c.DataConfidence,
				CheckHint:      c.CheckHint,
			})
		}
	}
	sortMatches(matched)
	res.MatchedTotal = len(matched)
	if len(matched) == 0 {
		res.CoverageNote = CoverageVersionUnaffected
		res.Note = fmt.Sprintf("%s %s 不低于本库已收录的修复版本（%s）。这只说明没有**已收录的版本型候选**，不代表这条入口无洞：逻辑/配置/鉴权类问题仍需实测。",
			name, res.Version, fixedLine(pf))
		return res, nil
	}
	res.CoverageNote = CoverageCandidate
	if len(matched) > MaxMatches {
		matched = matched[:MaxMatches]
		res.Note = fmt.Sprintf("命中 %d 条，按（未授权优先→影响高优先→非破坏优先）只列前 %d 条。", res.MatchedTotal, MaxMatches)
	}
	res.Matched = matched
	return res, nil
}

// sortMatches 按阶段 B3 规格排序：auth_required=false 在前 → impact 高在前 →
// destructive=true 垫底；同档按 CVE 号升序，保证同一输入每轮输出一致。
func sortMatches(list []Match) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.AuthRequired != b.AuthRequired {
			return !a.AuthRequired
		}
		if ia, ib := ImpactScore(a.Impact), ImpactScore(b.Impact); ia != ib {
			return ia > ib
		}
		if a.Destructive != b.Destructive {
			return !a.Destructive
		}
		return a.ID < b.ID
	})
}

// --- 影响分（漏洞类闭集 → 影响档位） ---

// impactScores 是漏洞类 → 影响分。档位来自阶段 B2 规格（rce/privesc/data_read 1.0 ｜
// sqli/ssrf/deser 0.9 ｜ lfi 0.8 ｜ idor/auth_bypass 0.7 ｜ info_leak 0.4），
// 攻击面矩阵的 EV 与这里的排序**共用这一张表**，两边才不会互相打脸。
var impactScores = map[string]float64{
	// RCE / 本地提权 / 容器逃逸：直接拿机器
	"rce_cmd":          1.0,
	"privesc_local":    1.0,
	"container_escape": 1.0,
	// 数据读取：文件/备份/凭据泄露
	"leak_file":      1.0,
	"leak_backup":    1.0,
	"creds_exposure": 1.0,
	// 注入/反序列化/请求走私
	"sqli":      0.9,
	"nosql":     0.9,
	"ssrf":      0.9,
	"deser":     0.9,
	"ssti":      0.9,
	"xxe":       0.9,
	"upload":    0.9,
	"smuggling": 0.9,
	// 文件读取/穿越
	"lfi_traversal": 0.8,
	// 越权/认证突破/弱口令
	"idor":        0.7,
	"auth_bypass": 0.7,
	"jwt":         0.7,
	"csrf":        0.7,
	"weak_pwd":    0.7,
	// 信息面
	"xss":       0.4,
	"misconfig": 0.4,
}

// unknownImpact 是闭集外类别的兜底分（中间值，不抬高也不埋掉）。
const unknownImpact = 0.5

// ImpactScore 返回漏洞类的影响分；闭集外的类别给 unknownImpact。
func ImpactScore(class string) float64 {
	if v, ok := impactScores[strings.ToLower(strings.TrimSpace(class))]; ok {
		return v
	}
	return unknownImpact
}

// ScoredClass 报告该类是否**显式**打过分（闭集外的类别不算）。用于"闭集每一类都要
// 有影响分"的守卫测试：漏一类就会退化成兜底值，排序随类别悄悄失真。
func ScoredClass(class string) (float64, bool) {
	v, ok := impactScores[strings.ToLower(strings.TrimSpace(class))]
	return v, ok
}

// Products 返回库中已收录的产品名（升序）。工具描述与文档生成用。
func Products() []string { return indexedProducts() }
