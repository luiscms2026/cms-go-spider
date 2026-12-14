package config

import (
	"fmt"
	"strings"
)

const (
	// SourceXJMH 是默认采集源（漫画/小说，需账号密码登录）。
	SourceXJMH = "xjmh"
	// SourcePPDrama 是 PP短剧加密接口采集源（短剧，游客设备登录，无需账号密码）。
	SourcePPDrama = "ppdrama"
)

type SourceConfig struct {
	Type       string
	URL        string
	BackupURLs []string
	Username   string
	Password   string
	PPDrama    PPDramaConfig
}

// DefaultPPDramaServerAddr 是与 xjmh 同时运行时 PP短剧 serve 的默认监听地址。
const DefaultPPDramaServerAddr = ":8082"

// LoadSourceConfig 从配置文件读取采集源地址和登录账号。
func LoadSourceConfig(config Config) (SourceConfig, error) {
	cfg := SourceConfig{
		Type:       strings.ToLower(strings.TrimSpace(config.API.Source)),
		URL:        strings.TrimSpace(config.API.CJURL),
		BackupURLs: config.API.BackupURLs,
		Username:   strings.TrimSpace(config.API.CJUserName),
		Password:   strings.TrimSpace(config.API.CJPwd),
		PPDrama:    config.API.PPDrama,
	}
	if cfg.Type == "" {
		cfg.Type = SourceXJMH
	}
	switch cfg.Type {
	case SourceXJMH:
		if cfg.URL == "" || cfg.Username == "" || cfg.Password == "" {
			return SourceConfig{}, fmt.Errorf("api.cj_url, api.cj_user_name and api.cj_pwd are required")
		}
	case SourcePPDrama:
		if cfg.URL == "" {
			return SourceConfig{}, fmt.Errorf("api.cj_url is required")
		}
	default:
		return SourceConfig{}, fmt.Errorf("unsupported api.source: %s", cfg.Type)
	}
	return cfg, nil
}

// LoadExtraPPDramaSource 返回与 xjmh 源同时运行的 PP短剧源：仅当主源为 xjmh 且配置了 api.ppdrama.cj_url 时 ok=true。
func LoadExtraPPDramaSource(config Config) (SourceConfig, bool) {
	primary := strings.ToLower(strings.TrimSpace(config.API.Source))
	url := strings.TrimSpace(config.API.PPDrama.URL)
	if (primary != "" && primary != SourceXJMH) || url == "" {
		return SourceConfig{}, false
	}
	pp := config.API.PPDrama
	if strings.TrimSpace(pp.ServerAddr) == "" {
		pp.ServerAddr = DefaultPPDramaServerAddr
	}
	return SourceConfig{
		Type:       SourcePPDrama,
		URL:        url,
		BackupURLs: pp.BackupURLs,
		PPDrama:    pp,
	}, true
}
