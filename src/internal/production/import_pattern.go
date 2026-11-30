package production

import (
	"net/http"
	"strings"

	"clothp/internal/auth"
	"clothp/internal/httpapi"
)

const defaultImportPatternCode = "grouped_by_product_code"

type importPatternRule struct {
	Title  string `json:"title"`
	Detail string `json:"detail"`
}

type importPatternBehavior struct {
	GroupKeyField      string
	FillDownFields     []string
	StyleFromGroupHead bool
	SkipSummaryTexts   []string
	MergeVariantGroups bool
	IgnoreDerivedCols  []string
}

type importPattern struct {
	Code        string              `json:"code"`
	Name        string              `json:"name"`
	Description string              `json:"description"`
	Rules       []importPatternRule `json:"rules"`
	Behavior    importPatternBehavior `json:"-"`
}

var importPatternList = []importPattern{
	{
		Code:        defaultImportPatternCode,
		Name:        "款号分组工序表",
		Description: "按款号分组的工序表（如工序表.xlsx），组内带小计行，款式只填在组首行",
		Rules: []importPatternRule{
			{Title: "有效列", Detail: "仅解析已映射的列；无表头的辅助列、数据透视表区域自动忽略"},
			{Title: "产品分组", Detail: "以“款号”列分组，款号相同的连续行属于同一产品"},
			{Title: "分组边界", Detail: "款号变化时工序号通常从 1 重新开始；若款号变化但工序号延续（如“上衣/裤子”部位切换），视为同一产品的不同部位，合并为一个产品"},
			{Title: "信息继承", Detail: "款号简称、款式在同一产品内向下继承；款式仅取该组第一行非空值，组内后续出现的值（如数量备注）不覆盖产品款式"},
			{Title: "小计行", Detail: "工序名称为“合计”或“合计：”的小计行自动跳过"},
			{Title: "派生列", Detail: "查询码等公式生成列不参与分组与校验，导入时按模板映射决定是否保留"},
		},
		Behavior: importPatternBehavior{
			GroupKeyField:      "product_code",
			FillDownFields:     []string{"short_code", "style_name", "customer_code", "customer_name"},
			StyleFromGroupHead: true,
			SkipSummaryTexts:   []string{"合计", "合计："},
			MergeVariantGroups: true,
			IgnoreDerivedCols:  []string{"query_code"},
		},
	},
	{
		Code:        "flat_rows",
		Name:        "逐行独立工序表",
		Description: "每行是一条独立工序记录，不做款号分组与向下继承",
		Rules: []importPatternRule{
			{Title: "逐行独立", Detail: "每一行按映射生成一条产品工序，款号、简称、款式必须逐行填写"},
			{Title: "不做继承", Detail: "空值保持为空，不从上一行继承款号、简称或款式"},
			{Title: "工序号", Detail: "按单元格原值保留，不检查分组边界是否从 1 开始"},
			{Title: "小计行", Detail: "工序名称为“合计”或“合计：”的行自动跳过"},
		},
		Behavior: importPatternBehavior{
			GroupKeyField:    "product_code",
			SkipSummaryTexts: []string{"合计", "合计："},
		},
	},
}

func productVariantBase(code string) string {
	base := strings.TrimSpace(code)
	for _, suffix := range []string{"上衣", "裤子", "裙子", "外套", "套装"} {
		if strings.HasSuffix(base, suffix) {
			return strings.TrimSuffix(base, suffix)
		}
	}
	return base
}

func getImportPattern(code string) importPattern {
	for _, item := range importPatternList {
		if item.Code == code {
			return item
		}
	}
	return importPatternList[0]
}

func registerImportPatterns(api *httpapi.API) {
	api.Handle("GET /api/v1/import-patterns", "settings:read,product:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		return httpapi.JSON(w, 200, map[string]any{"items": importPatternList})
	})
}
