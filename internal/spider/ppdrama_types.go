package spider

// ppDramaType 是 PP短剧在 xjmh_book / xjmh_chapter / xjmh_category 中使用的 type 值，经 OpenAPI /api/provide/vod 输出。
// 旧版本按 comic 入库，可用 migrate-drama 命令迁移历史数据。
const ppDramaType = dramaType

// ppDramaAppConfig 是 /s-d/users/appConfig 返回的站点配置片段。
type ppDramaAppConfig struct {
	AppConfig struct {
		FilterGenresList []string `json:"filterGenresList"`
		HomeGenresList   []string `json:"homeGenresList"`
	} `json:"appConfig"`
}

// ppDramaFilterResp 是 /s-d/content/filterVideo 分页响应。
type ppDramaFilterResp struct {
	FilterVideoList []ppDramaVideo `json:"filterVideoList"`
}

// ppDramaVideo 是短剧条目（字段沿用源站 MacCMS 风格命名）。
type ppDramaVideo struct {
	VodID           flexString       `json:"vod_id"`
	VodName         string           `json:"vod_name"`
	VodPic          string           `json:"vod_pic"`
	VodHits         flexString       `json:"vod_hits"`
	VodRemark       string           `json:"vod_remark"`
	Coins           int              `json:"coins"`
	CollectQty      int              `json:"collectQty"`
	ContentType     int              `json:"contentType"`
	HasPreview      int              `json:"hasPreview"`
	LimitedTimeFree bool             `json:"limitedTimeFree"`
	StartFeeEpisode int              `json:"startFeeEpisode"`
	UnlockType      int              `json:"unlockType"`
	Extra           ppDramaVideoMeta `json:"extra"`
}

// ppDramaVideoMeta 是短剧 extra 字段。
type ppDramaVideoMeta struct {
	TotalEpisodes int    `json:"totalEpisodes"`
	Genres        string `json:"genres"`
	// SerialFlag：1 连载，2 完结。
	SerialFlag int    `json:"serialFlag"`
	Desc       string `json:"desc"`
}

// ppDramaDetailResp 是 /s-d/content/queryDramaDetail 响应。
type ppDramaDetailResp struct {
	VideoEpisodeList []ppDramaEpisode `json:"videoEpisodeList"`
	VideoRes         ppDramaVideo     `json:"videoRes"`
}

// ppDramaEpisode 是剧集条目；未解锁剧集源站不下发 playUrls。
type ppDramaEpisode struct {
	EpisodeID flexString       `json:"episodeId"`
	PlayURLs  []ppDramaPlayURL `json:"playUrls,omitempty"`
}

// ppDramaPlayURL 是剧集播放地址（m3u8）及清晰度。
type ppDramaPlayURL struct {
	PlayURL string `json:"playUrl"`
	RztName string `json:"rztName"`
}
