package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"maccms_spider/internal/storage"
)

// Config 是 config.json 的顶层配置结构。
type Config struct {
	MySQL   MySQLConfig    `json:"mysql"`
	API     APIConfig      `json:"api"`
	Spider  SpiderConfig   `json:"spider"`
	Storage storage.Config `json:"storage"`
	Server  ServerConfig   `json:"server"`
	OpenAPI OpenAPIConfig  `json:"openapi"`
}

// MySQLConfig 保存数据库连接参数。
type MySQLConfig struct {
	Host      string `json:"host"`
	Port      int    `json:"port"`
	User      string `json:"user"`
	Password  string `json:"password"`
	Database  string `json:"database"`
	Charset   string `json:"charset"`
	ParseTime bool   `json:"parse_time"`
}

// APIConfig 保存源站请求的登录、备用域名和超时配置。
type APIConfig struct {
	// Source 选择采集源实现：xjmh（默认，漫画/小说）或 ppdrama（PP短剧加密接口）。
	Source      string        `json:"source,omitempty"`
	CJURL       string        `json:"cj_url"`
	CJUserName  string        `json:"cj_user_name"`
	CJPwd       string        `json:"cj_pwd"`
	BackupURLs  []string      `json:"backup_urls"`
	TimeoutSecs int           `json:"timeout_secs"`
	PPDrama     PPDramaConfig `json:"ppdrama"`
	// Article 为普通文章站点来源，采集结果按小说（type=novel，单章节）入库，与 xjmh 同时运行。
	Article ArticleConfig `json:"article"`
	// Drama 为短剧（type=drama）采集配置，经 OpenAPI /api/provide/vod 输出。
	Drama DramaConfig `json:"drama"`
}

// DramaConfig 保存短剧采集配置：PP短剧 使用 api.ppdrama，xjmh 与黄果短剧见各自字段。
type DramaConfig struct {
	// ExcludeKeywords 为短剧过滤关键词：标题、标签或简介命中任一关键词（不区分大小写）的短剧不入库。
	// 省略时使用 DefaultDramaExcludeKeywords；显式写 [] 表示不过滤。
	ExcludeKeywords []string            `json:"exclude_keywords"`
	XJMH            XJMHDramaConfig     `json:"xjmh"`
	Huangguo        HuangguoDramaConfig `json:"huangguo"`
	// HuangguoTags 为黄果短剧官网（huangguo.com）标签页采集，经 OpenAPI /api/provide/huangguo/vod 单独输出。
	HuangguoTags HuangguoTagsDramaConfig `json:"huangguo_tags"`
	// Xyezy 为星夜资源站（xyezy.com，MacCMS 资源站）采集，经 OpenAPI /api/provide/xyezy/vod 单独输出。
	Xyezy XyezyDramaConfig `json:"xyezy"`
}

// XJMHDramaConfig 控制 xjmh 视频采集：只采集 VIP 免费（账号可直接播放）的视频，每个视频为单集短剧。
type XJMHDramaConfig struct {
	// Enabled 缺省启用（主源为 xjmh 时）。
	Enabled *bool `json:"enabled,omitempty"`
	// Types 为源站视频类型，缺省 video、cartoon。
	Types []string `json:"types,omitempty"`
}

// On 表示是否采集 xjmh 视频（缺省启用）。
func (c XJMHDramaConfig) On() bool { return c.Enabled == nil || *c.Enabled }

// HuangguoDramaConfig 控制黄果短剧站点采集；url 为空时不启用。
type HuangguoDramaConfig struct {
	// URL 为站点地址（可为会跳转到当前域名的入口地址）。
	URL string `json:"url"`
	// Sections 为采集的栏目路径，缺省 /duanju/、/manju/。
	Sections []string `json:"sections,omitempty"`
	// MaxPages 为每个栏目每轮最多翻阅的列表页数，0（默认）表示不限。
	MaxPages int `json:"max_pages,omitempty"`
}

// HuangguoTagsDramaConfig 控制黄果短剧官网标签页采集；urls 为空时不启用。
type HuangguoTagsDramaConfig struct {
	// URLs 为标签页完整地址，例如 https://huangguo.com/tags/guoguonvshen。
	URLs []string `json:"urls"`
	// MediaURL 为播放 m3u8 所在的接口域名（站点前端 JS 中的 apiBaseUrl），缺省 DefaultHuangguoTagsMediaURL。
	MediaURL string `json:"media_url,omitempty"`
	// ImageURL 为封面图片域名（站点配置中的 IMAGE 线路），缺省 DefaultHuangguoTagsImageURL。
	ImageURL string `json:"image_url,omitempty"`
	// MaxPages 为每个标签每轮最多翻阅的列表页数，0（默认）表示不限。
	MaxPages int `json:"max_pages,omitempty"`
}

// XyezyDramaConfig 控制星夜资源站（MacCMS 资源站）采集；url 为空时不启用。
type XyezyDramaConfig struct {
	// URL 为站点地址（如 https://xyezy.com），按站点的 MacCMS 采集接口 /api.php/provide/vod/ 采集。
	URL string `json:"url"`
	// MaxPages 为每轮最多翻阅的接口页数（每页 30 部），0（默认）表示不限。
	MaxPages int `json:"max_pages,omitempty"`
}

// DefaultHuangguoTagsMediaURL / DefaultHuangguoTagsImageURL 取自 huangguo.com 前端 JS 与站点配置，站点更换线路时在配置中覆盖。
const (
	DefaultHuangguoTagsMediaURL = "https://dqsibjrdsxx5r.cloudfront.net"
	DefaultHuangguoTagsImageURL = "https://zzzznnn.lkkwip.cn"
)

// DefaultDramaExcludeKeywords 过滤疑似涉及未成年人的短剧。
var DefaultDramaExcludeKeywords = []string{
	"萝莉", "幼女", "幼童", "幼幼", "未成年", "儿童", "小学", "初中", "高中", "高一", "高二", "高三",
	"中学", "女高", "学生妹", "JK",
}

// DefaultHuangguoSections 为黄果短剧默认采集栏目（成人短剧、成人漫剧）。
var DefaultHuangguoSections = []string{"/duanju/", "/manju/"}

// DefaultXJMHDramaTypes 为 xjmh 默认采集的视频类型。
var DefaultXJMHDramaTypes = []string{"video", "cartoon"}

// ArticleConfig 保存文章站点采集配置；sources 为空时不启用。
type ArticleConfig struct {
	UserAgent string          `json:"user_agent,omitempty"`
	Sources   []ArticleSource `json:"sources"`
}

// ArticleSource 描述一个文章列表来源。
type ArticleSource struct {
	// Name 为来源标识，同时作为 xjmh_category 分类名（未设置 category 时）与作品 ID 的一部分，设置后不要修改。
	Name string `json:"name"`
	URL  string `json:"url"`
	// Category 为首页导航中分类链接的文字，非空时先进入该分类列表页再采集。
	Category string `json:"category,omitempty"`
	// LinkSelector 为列表页文章链接的 CSS 选择器；为空时按链接文字长度自动识别。
	LinkSelector string `json:"link_selector,omitempty"`
	// ContentSelector 为正文 CSS 选择器；为空时自动提取正文。
	ContentSelector string `json:"content_selector,omitempty"`
	// NextSelector 为列表页「下一页」链接的 CSS 选择器；为空时自动识别（rel=next、下一页、页码等）。
	NextSelector string `json:"next_selector,omitempty"`
	// ContentLinkSelector 非空时，文章页只是简介页：标题与封面取自文章页，再进入其中第一个匹配的同站链接
	// （如「开始阅读」）提取正文。为空时直接从文章页提取。
	ContentLinkSelector string `json:"content_link_selector,omitempty"`
	// Limit 为每轮最多采集的文章数，0（默认）表示不限，从第一页采集到最后一页。
	Limit int `json:"limit,omitempty"`
	// MaxPages 为每轮最多翻阅的列表页数，0（默认）表示不限。
	MaxPages int   `json:"max_pages,omitempty"`
	Enabled  *bool `json:"enabled,omitempty"`
}

// On 表示该来源是否启用（缺省启用）。
func (s ArticleSource) On() bool { return s.Enabled == nil || *s.Enabled }

// PPDramaConfig 保存 PP短剧（com.drama.h5.*）加密接口参数，均取自站点前端 JS，站点更新时可在此调整。
type PPDramaConfig struct {
	SignKey   string `json:"sign_key"`
	BundleID  string `json:"bundle_id"`
	ChannelID string `json:"channel_id"`
	// DeviceID 为空时每次启动随机生成（前缀 H5-），固定后源站会复用同一个游客账号。
	DeviceID string `json:"device_id"`
	PageSize int    `json:"page_size"`

	// 以下字段用于与 xjmh 源同时采集：api.source 为 xjmh 且 cj_url 非空时，start/serve 额外运行 PP短剧采集。
	URL        string   `json:"cj_url,omitempty"`
	BackupURLs []string `json:"backup_urls,omitempty"`
	// PlaySignKey 为前端播放器给 m3u8 加签（?sign=&t=）的密钥；为空时使用内置值。
	PlaySignKey string `json:"play_sign_key,omitempty"`
	// ServerAddr 为同时运行时 PP短剧 serve 的监听地址，默认 :8082（server.addr 由 xjmh 使用）。
	ServerAddr string `json:"server_addr,omitempty"`
}

// SpiderConfig 控制章节采集策略。
type SpiderConfig struct {
	ChapterPageSize int  `json:"chapter_page_size"`
	FetchChapters   bool `json:"fetch_chapters"`
	// ImageWorkers 限制单章漫画图片的并发下载数，避免无限并发触发源站限流导致缺图；缺省时取内置默认值。
	ImageWorkers int `json:"image_workers"`
}

// ServerConfig 保存 HTTP 服务监听地址。
type ServerConfig struct {
	Addr string `json:"addr"`
}

// OpenAPIConfig 保存对外查询接口服务配置。
type OpenAPIConfig struct {
	Addr             string `json:"addr"`
	PageSize         int    `json:"page_size"`
	MaxPageSize      int    `json:"max_page_size"`
	ExposeProvideArt *bool  `json:"expose_provide_art,omitempty"`
	// VodPlayFrom 为 /api/provide/vod 输出的 vod_play_from（需与 MacCMS 后台播放器编码一致），缺省 dplayer。
	VodPlayFrom string `json:"vod_play_from,omitempty"`
	// VodHiddenIDPrefixes 为暂停输出的短剧来源（作品/分类 ID 前缀，如 hg2_）：/api/provide/vod 与 /api/provide/huangguo/vod
	// 都不再输出，数据保留，删除配置并重启 openapi 即恢复。用于源站播放不可用时避免向 MacCMS 输出无法播放的短剧。
	VodHiddenIDPrefixes []string `json:"vod_hidden_id_prefixes,omitempty"`
}

// DefaultVodPlayFrom 是 MacCMS 自带、支持 m3u8 的播放器编码。
const DefaultVodPlayFrom = "dplayer"

// ArtExposed reports whether GET /api/provide/art is served (default true when omitted).
func (c OpenAPIConfig) ArtExposed() bool {
	if c.ExposeProvideArt == nil {
		return true
	}
	return *c.ExposeProvideArt
}

// Default 返回可直接写入 config.json 的默认配置。
func Default() Config {
	return Config{
		MySQL: MySQLConfig{
			Host:      "127.0.0.1",
			Port:      3306,
			User:      "root",
			Password:  "",
			Database:  "maccms_spider",
			Charset:   "utf8mb4",
			ParseTime: true,
		},
		API: APIConfig{
			BackupURLs: []string{
				"https://app.bqpwlw.com",
				"https://app.fxrwang.com",
				"https://app.cqpwang.com",
				"https://app.exrwl.com",
				"https://app.dqyxr.com",
				"https://app.qyxrwl.com",
				"https://app.qypaizhuo.com",
			},
			TimeoutSecs: 30,
			PPDrama:     DefaultPPDramaConfig(),
		},
		Spider: SpiderConfig{
			ChapterPageSize: 100,
			FetchChapters:   true,
			ImageWorkers:    6,
		},
		Storage: storage.DefaultConfig(),
		Server: ServerConfig{
			Addr: ":8080",
		},
		OpenAPI: OpenAPIConfig{
			Addr:        ":8081",
			PageSize:    20,
			MaxPageSize: 200,
		},
	}
}

// DefaultPPDramaConfig 返回 PP短剧接口的默认参数。
func DefaultPPDramaConfig() PPDramaConfig {
	return PPDramaConfig{
		SignKey:   "L09oo_9oR#^pakik",
		BundleID:  "com.drama.h5.dj77",
		ChannelID: "102",
		PageSize:  30,
	}
}

// Load 读取配置文件，并补齐缺失的默认值。
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, err
	}
	applyDefaults(&cfg)
	return cfg, nil
}

// CreateDefault 在目标路径不存在时写入默认配置文件。
func CreateDefault(path string) error {
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("config already exists: %s", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	cfg := Default()
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0644)
}

// DSN 将 MySQL 配置转换为 go-sql-driver/mysql 可识别的连接串。
func (c Config) DSN() string {
	charset := c.MySQL.Charset
	if charset == "" {
		charset = "utf8mb4"
	}
	parseTime := "false"
	if c.MySQL.ParseTime {
		parseTime = "true"
	}
	return fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?charset=%s&parseTime=%s&loc=Local",
		c.MySQL.User,
		c.MySQL.Password,
		c.MySQL.Host,
		c.MySQL.Port,
		c.MySQL.Database,
		charset,
		parseTime,
	)
}

func applyDefaults(cfg *Config) {
	// 只补齐零值字段，保留用户显式写入的配置。
	def := Default()
	if cfg.MySQL.Host == "" {
		cfg.MySQL.Host = def.MySQL.Host
	}
	if cfg.MySQL.Port == 0 {
		cfg.MySQL.Port = def.MySQL.Port
	}
	if cfg.MySQL.User == "" {
		cfg.MySQL.User = def.MySQL.User
	}
	if cfg.MySQL.Database == "" {
		cfg.MySQL.Database = def.MySQL.Database
	}
	if cfg.MySQL.Charset == "" {
		cfg.MySQL.Charset = def.MySQL.Charset
	}
	if cfg.API.TimeoutSecs == 0 {
		cfg.API.TimeoutSecs = def.API.TimeoutSecs
	}
	if cfg.API.PPDrama.SignKey == "" {
		cfg.API.PPDrama.SignKey = def.API.PPDrama.SignKey
	}
	if cfg.API.PPDrama.BundleID == "" {
		cfg.API.PPDrama.BundleID = def.API.PPDrama.BundleID
	}
	if cfg.API.PPDrama.ChannelID == "" {
		cfg.API.PPDrama.ChannelID = def.API.PPDrama.ChannelID
	}
	if cfg.API.PPDrama.PageSize <= 0 {
		cfg.API.PPDrama.PageSize = def.API.PPDrama.PageSize
	}
	if cfg.Spider.ChapterPageSize == 0 {
		cfg.Spider.ChapterPageSize = def.Spider.ChapterPageSize
	}
	if cfg.Spider.ImageWorkers <= 0 {
		cfg.Spider.ImageWorkers = def.Spider.ImageWorkers
	}
	storage.ApplyDefaults(&cfg.Storage)
	if cfg.Server.Addr == "" {
		cfg.Server.Addr = def.Server.Addr
	}
	if cfg.OpenAPI.Addr == "" {
		cfg.OpenAPI.Addr = def.OpenAPI.Addr
	}
	if cfg.OpenAPI.PageSize <= 0 {
		cfg.OpenAPI.PageSize = def.OpenAPI.PageSize
	}
	if cfg.OpenAPI.MaxPageSize <= 0 {
		cfg.OpenAPI.MaxPageSize = def.OpenAPI.MaxPageSize
	}
	if cfg.OpenAPI.MaxPageSize < cfg.OpenAPI.PageSize {
		cfg.OpenAPI.MaxPageSize = cfg.OpenAPI.PageSize
	}
	if cfg.OpenAPI.VodPlayFrom == "" {
		cfg.OpenAPI.VodPlayFrom = DefaultVodPlayFrom
	}
	if cfg.API.Drama.ExcludeKeywords == nil {
		cfg.API.Drama.ExcludeKeywords = append([]string(nil), DefaultDramaExcludeKeywords...)
	}
	if len(cfg.API.Drama.XJMH.Types) == 0 {
		cfg.API.Drama.XJMH.Types = append([]string(nil), DefaultXJMHDramaTypes...)
	}
	if cfg.API.Drama.HuangguoTags.MediaURL == "" {
		cfg.API.Drama.HuangguoTags.MediaURL = DefaultHuangguoTagsMediaURL
	}
	if cfg.API.Drama.HuangguoTags.ImageURL == "" {
		cfg.API.Drama.HuangguoTags.ImageURL = DefaultHuangguoTagsImageURL
	}
	if len(cfg.API.Drama.Huangguo.Sections) == 0 {
		cfg.API.Drama.Huangguo.Sections = append([]string(nil), DefaultHuangguoSections...)
	}
}
