package agent

import (
	"context"
	"encoding/json"

	"github.com/Autumn-27/artex/internal/vulndb"
	actool "github.com/Autumn-27/norma/tool"
)

// 阶段 B3：把离线候选漏洞库做成原生工具。
//
// 解决的问题：版本信息一旦被 worker 读到（"X-Powered-By: PHP/8.3.12"），模型原本只能
// 靠"记忆"猜有没有洞，而且经常猜错方向。lookup_vuln 把"这站是 PHP 8.3.12"直接变成
// "这几条候选 + 每条怎么验 + 修在哪个版本"，让意图从"盲 fuzz"变成"定向验证"。
//
// 数据是 internal/vulndb 里 go:embed 的只读副本，**不依赖运行时目录、不联网**：
// 离线、可复现、不会因为外网抖动影响规划。语料维护在 data/vulndb（见其 README）。
//
// 为什么用 readTool 而不是 readExpTool：它不需要探索图，任何 agent（含不在任务里的
// auto/asset_mapper）都能用，nil-store 的目录空壳也能安全构造。

// lookupVuln 注册 lookup_vuln 工具。
func (t *ToolSet) lookupVuln() actool.CoreTool {
	return readTool("lookup_vuln",
		"查离线候选漏洞库（本地数据，秒回）：给定产品与版本，返回覆盖率结论 coverage_note 与候选清单。"+
			"coverage_note 五种取值必须看清——"+
			"candidate=该版本落在某条已收录 CVE 的受影响区间（按未授权优先/影响高优先/非破坏优先排好序，最多 6 条，每条带 impact、check_available="+
			"template|semi|none、destructive、fixed_in 与 check_hint 验证线索）；"+
			"version_unaffected=没有已收录的**版本型**候选（不等于这个入口无洞，逻辑/配置/鉴权仍要实测）；"+
			"product_not_indexed=产品没入库（不是'没洞'，改按已知机理实测）；"+
			"branch_not_indexed=这个版本分支没有修复线数据（不是'不受影响'，需人工核对公告）；"+
			"unparsable_version=版本号没读准，先把版本读准再查。"+
			"典型用法：指纹/响应头/报错页拿到产品版本 → lookup_vuln → candidate 且 check_available=template|semi 时按 check_hint 做定向验证；destructive=true 只做被动版本判定，别主动打。",
		obj(map[string]any{
			"product": str("产品名或别名，如 php / php-fpm / php-cgi / thinkphp"),
			"version": str("版本号，如 8.3.12（两段 8.3 也接受）。必须是真实读到的版本，别猜"),
		}, "product", "version"),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			var a struct {
				Product string `json:"product"`
				Version string `json:"version"`
			}
			_ = json.Unmarshal(in, &a)
			res, err := vulndb.Lookup(a.Product, a.Version)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			return jsonResult(res)
		})
}
