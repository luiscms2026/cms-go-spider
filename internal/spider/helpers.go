package spider

import (
	"encoding/json"
)

// firstNonEmpty 返回第一个非空字符串。
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// v220CategoryIDList 提取源站分类数组中的有效分类 id。
func v220CategoryIDList(categories []oid) []string {
	ids := make([]string, 0, len(categories))
	for _, category := range categories {
		if category.OID != "" {
			ids = append(ids, category.OID)
		}
	}
	return ids
}

// marshalStringList 将字符串列表保存为数据库中的 JSON 数组文本。
func marshalStringList(values []string) string {
	if len(values) == 0 {
		return "[]"
	}
	data, _ := json.Marshal(values)
	return string(data)
}
