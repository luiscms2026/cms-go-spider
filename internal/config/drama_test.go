package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadTestConfig(t *testing.T, body string) Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestLoadAppliesDramaDefaults(t *testing.T) {
	cfg := loadTestConfig(t, `{"api":{}}`)
	if cfg.OpenAPI.VodPlayFrom != DefaultVodPlayFrom {
		t.Fatalf("expected default vod_play_from, got %q", cfg.OpenAPI.VodPlayFrom)
	}
	if len(cfg.API.Drama.ExcludeKeywords) != len(DefaultDramaExcludeKeywords) {
		t.Fatalf("expected default exclude keywords, got %v", cfg.API.Drama.ExcludeKeywords)
	}
	if strings.Join(cfg.API.Drama.XJMH.Types, ",") != "video,cartoon" || !cfg.API.Drama.XJMH.On() {
		t.Fatalf("unexpected xjmh drama defaults: %+v", cfg.API.Drama.XJMH)
	}
	if strings.Join(cfg.API.Drama.Huangguo.Sections, ",") != "/duanju/,/manju/" || cfg.API.Drama.Huangguo.URL != "" {
		t.Fatalf("unexpected huangguo defaults: %+v", cfg.API.Drama.Huangguo)
	}
}

func TestLoadKeepsExplicitEmptyExcludeKeywordsAndDisabledXJMH(t *testing.T) {
	cfg := loadTestConfig(t, `{"api":{"drama":{"exclude_keywords":[],"xjmh":{"enabled":false}}},"openapi":{"vod_play_from":"m3u8"}}`)
	if cfg.API.Drama.ExcludeKeywords == nil || len(cfg.API.Drama.ExcludeKeywords) != 0 {
		t.Fatalf("explicit [] must disable filtering, got %v", cfg.API.Drama.ExcludeKeywords)
	}
	if cfg.API.Drama.XJMH.On() {
		t.Fatal("expected xjmh drama collection disabled")
	}
	if cfg.OpenAPI.VodPlayFrom != "m3u8" {
		t.Fatalf("expected configured vod_play_from, got %q", cfg.OpenAPI.VodPlayFrom)
	}
}
