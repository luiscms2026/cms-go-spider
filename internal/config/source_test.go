package config

import (
	"strings"
	"testing"
)

func TestLoadSourceConfigReadsAPIConfig(t *testing.T) {
	cfg, err := LoadSourceConfig(Config{
		API: APIConfig{
			CJURL:      " https://source.test/v221 ",
			CJUserName: " user-1 ",
			CJPwd:      " pass-1 ",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	if cfg.URL != "https://source.test/v221" || cfg.Username != "user-1" || cfg.Password != "pass-1" {
		t.Fatalf("unexpected source config: %#v", cfg)
	}
}

func TestLoadSourceConfigRejectsIncompleteAPIConfig(t *testing.T) {
	_, err := LoadSourceConfig(Config{
		API: APIConfig{
			CJURL:      "https://source.test/v221",
			CJUserName: "",
			CJPwd:      "pass-1",
		},
	})
	if err == nil {
		t.Fatal("expected incomplete source config error")
	}
	if !strings.Contains(err.Error(), "api.cj_url") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestLoadSourceConfigDefaultsToXJMH(t *testing.T) {
	cfg, err := LoadSourceConfig(Config{API: APIConfig{CJURL: "https://source.test/v221", CJUserName: "u", CJPwd: "p"}})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Type != SourceXJMH {
		t.Fatalf("expected default source %q, got %q", SourceXJMH, cfg.Type)
	}
}

func TestLoadSourceConfigPPDramaDoesNotRequireCredentials(t *testing.T) {
	cfg, err := LoadSourceConfig(Config{API: APIConfig{Source: " PPDrama ", CJURL: "https://www.cfdstu.cc:7788", PPDrama: PPDramaConfig{ChannelID: "95"}}})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Type != SourcePPDrama || cfg.URL != "https://www.cfdstu.cc:7788" || cfg.PPDrama.ChannelID != "95" {
		t.Fatalf("unexpected source config: %#v", cfg)
	}
	if _, err := LoadSourceConfig(Config{API: APIConfig{Source: SourcePPDrama}}); err == nil {
		t.Fatal("expected missing cj_url error")
	}
}

func TestLoadSourceConfigRejectsUnknownSource(t *testing.T) {
	if _, err := LoadSourceConfig(Config{API: APIConfig{Source: "other", CJURL: "https://x.test"}}); err == nil {
		t.Fatal("expected unsupported source error")
	}
}

func TestLoadExtraPPDramaSource(t *testing.T) {
	base := Config{API: APIConfig{CJURL: "https://xjmh.test/v221", CJUserName: "u", CJPwd: "p", BackupURLs: []string{"https://xjmh-backup.test"}}}

	if _, ok := LoadExtraPPDramaSource(base); ok {
		t.Fatal("expected no extra source without api.ppdrama.cj_url")
	}

	withPP := base
	withPP.API.PPDrama = PPDramaConfig{URL: " https://pp.test:7788 ", ChannelID: "102"}
	src, ok := LoadExtraPPDramaSource(withPP)
	if !ok || src.Type != SourcePPDrama || src.URL != "https://pp.test:7788" || src.PPDrama.ChannelID != "102" {
		t.Fatalf("unexpected extra source: ok=%v %+v", ok, src)
	}
	if len(src.BackupURLs) != 0 {
		t.Fatalf("extra source must not inherit xjmh backup urls, got %v", src.BackupURLs)
	}
	if src.PPDrama.ServerAddr != DefaultPPDramaServerAddr {
		t.Fatalf("expected default server addr, got %q", src.PPDrama.ServerAddr)
	}

	primaryPP := withPP
	primaryPP.API.Source = SourcePPDrama
	if _, ok := LoadExtraPPDramaSource(primaryPP); ok {
		t.Fatal("expected no extra source when api.source is ppdrama")
	}
}
