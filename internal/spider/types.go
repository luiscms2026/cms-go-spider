package spider

import (
	"encoding/json"
	"strconv"
)

// flexString 兼容源站可能返回字符串、数字或布尔值的字段。
type flexString string

// UnmarshalJSON 将多种 JSON 标量统一转换成字符串。
func (s *flexString) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err == nil {
		*s = flexString(text)
		return nil
	}
	var number json.Number
	if err := json.Unmarshal(data, &number); err == nil {
		*s = flexString(number.String())
		return nil
	}
	var boolean bool
	if err := json.Unmarshal(data, &boolean); err == nil {
		*s = flexString(strconv.FormatBool(boolean))
		return nil
	}
	return nil
}

// String 返回字段的字符串表示。
func (s flexString) String() string {
	return string(s)
}

// oid 匹配 Mongo 风格的 {"$oid": "..."} 标识结构。
type oid struct {
	OID string `json:"$oid"`
}

// category 表示源站配置中的分类项。
type category struct {
	ID   oid    `json:"_id"`
	Name string `json:"name"`
	Type string `json:"type"`
	Sort int    `json:"sort"`
}

// siteConfig 是 /index/getConfig 返回的站点配置片段。
type siteConfig struct {
	Categories struct {
		Comic   []category `json:"comic"`
		Cartoon []category `json:"cartoon"`
		Video   []category `json:"video"`
		Novel   []category `json:"novel"`
	} `json:"categorys"`
}

// v220SearchCategoryReq 是 v220 分类搜索接口请求体。
type v220SearchCategoryReq struct {
	Search v220SearchFilters `json:"search"`
	Type   string            `json:"type"`
	Page   int               `json:"page"`
}

// v220SearchFilters 保存分类搜索筛选条件；空字符串表示不限制。
type v220SearchFilters struct {
	VipFree    string `json:"vipFree"`
	Status     string `json:"status"`
	CategoryID string `json:"category_id"`
	Tags       string `json:"tags"`
	Search     string `json:"search"`
	Duration   string `json:"duration"`
	Sort       string `json:"sort"`
}

// v220SearchCategoryResp 是分类列表接口响应。
type v220SearchCategoryResp struct {
	Total       int            `json:"total"`
	PerPage     int            `json:"per_page"`
	CurrentPage int            `json:"current_page"`
	LastPage    int            `json:"last_page"`
	Data        []v220ListItem `json:"data"`
	HasMore     bool           `json:"has_more"`
}

// v220ListItem 是源站书籍列表中的单个漫画或小说条目。
type v220ListItem struct {
	ID             oid        `json:"_id"`
	Type           string     `json:"type"`
	Title          string     `json:"title"`
	ChapterCount   int        `json:"chapterCount"`
	ReadCount      string     `json:"readCount"`
	Score          flexString `json:"score"`
	VipFree        bool       `json:"vipFree"`
	Status         int        `json:"status"`
	CategoryIDs    []oid      `json:"categorys"`
	CoverPortSmall string     `json:"cover_port_small"`
	SourceCoverURL string     `json:"cover_url"`
	Cover          string     `json:"cover"`
}

// v220ChapterListReq 是章节分页接口请求体。
type v220ChapterListReq struct {
	BookID   string `json:"book_id"`
	Page     int    `json:"page"`
	PageSize int    `json:"pageSize"`
}

// v220ChapterDetailReq 是章节内容接口请求体。
type v220ChapterDetailReq struct {
	BookID    string `json:"book_id"`
	ChapterID string `json:"chapter_id"`
	Page      int    `json:"page"`
}

// v220ChapterListResp 是章节分页接口响应。
type v220ChapterListResp struct {
	Error string          `json:"error"`
	Code  int             `json:"code"`
	Data  v220ChapterPage `json:"data"`
}

// v220ChapterDetailResp 是章节内容接口响应。
type v220ChapterDetailResp struct {
	Error string               `json:"error"`
	Code  int                  `json:"code"`
	Data  v220ChapterDetailBox `json:"data"`
}

// v220ChapterDetailBox 保存章节详情响应的 data 包装层。
type v220ChapterDetailBox struct {
	Chapter v220ChapterDetail `json:"chapter"`
}

// v220ChapterDetail 保存章节详情中的内容字段。
type v220ChapterDetail struct {
	Type      string        `json:"type"`
	Path      string        `json:"path"`
	Content   string        `json:"content"`
	ImageList v220ImageList `json:"imageList"`
}

// v220ImageList 保存漫画章节图片分页数据。
type v220ImageList struct {
	Total       int             `json:"total"`
	PerPage     int             `json:"per_page"`
	CurrentPage int             `json:"current_page"`
	LastPage    int             `json:"last_page"`
	Data        []v220ImageItem `json:"data"`
	HasMore     bool            `json:"has_more"`
}

// v220ImageItem 是漫画章节图片条目。
type v220ImageItem struct {
	ID        oid    `json:"_id"`
	BookID    oid    `json:"book_id"`
	ChapterID oid    `json:"chapter_id"`
	Image     string `json:"image"`
	ImageURL  string `json:"image_url"`
}

// v220ChapterPage 保存章节分页数据和翻页状态。
type v220ChapterPage struct {
	Total       int               `json:"total"`
	PerPage     int               `json:"per_page"`
	CurrentPage int               `json:"current_page"`
	LastPage    int               `json:"last_page"`
	Data        []v220ChapterItem `json:"data"`
	HasMore     bool              `json:"has_more"`
}

// v220ChapterItem 是源站章节列表中的单个章节条目。
type v220ChapterItem struct {
	ID             oid        `json:"_id"`
	Type           string     `json:"type"`
	BookID         oid        `json:"book_id"`
	Title          string     `json:"title"`
	FreeFlag       bool       `json:"freeFlag"`
	VipFree        bool       `json:"vipFree"`
	Sequence       int        `json:"sequence"`
	SourceCoverURL string     `json:"cover_url"`
	Free           bool       `json:"free"`
	Cover          string     `json:"cover"`
	Score          flexString `json:"score"`
	Flag           string     `json:"flag"`
	Fill           string     `json:"fill"`
	SourceContent  string     `json:"-"`
	Content        string     `json:"-"`
}
