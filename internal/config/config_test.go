package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultConfigHasRequiredValues(t *testing.T) {
	cfg := Default()

	if cfg.API.TimeoutSecs <= 0 {
		t.Fatal("expected default API timeout")
	}
	if cfg.MySQL.Host == "" || cfg.MySQL.Database == "" {
		t.Fatal("expected default MySQL host and database")
	}
	if cfg.Spider.ChapterPageSize <= 0 {
		t.Fatal("expected positive spider chapter page size")
	}
	if cfg.Server.Addr == "" {
		t.Fatal("expected default server addr")
	}
	if cfg.OpenAPI.Addr == "" {
		t.Fatal("expected default openapi addr")
	}
	if cfg.OpenAPI.PageSize <= 0 || cfg.OpenAPI.MaxPageSize < cfg.OpenAPI.PageSize {
		t.Fatal("expected valid openapi pagination defaults")
	}
}

func TestCreateDefaultDoesNotOverwriteExistingConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"custom":true}`), 0644); err != nil {
		t.Fatal(err)
	}

	if err := CreateDefault(path); err == nil {
		t.Fatal("expected error when config already exists")
	}
}

func TestCreateDefaultWritesReadableConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")

	if err := CreateDefault(path); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MySQL.User == "" {
		t.Fatal("expected default MySQL user")
	}
}

func TestLoadFillsPPDramaDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"api":{"source":"ppdrama","cj_url":"https://www.cfdstu.cc:7788","ppdrama":{"channel_id":"95"}}}`), 0644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	def := DefaultPPDramaConfig()
	got := cfg.API.PPDrama
	if got.ChannelID != "95" || got.SignKey != def.SignKey || got.BundleID != def.BundleID || got.PageSize != def.PageSize {
		t.Fatalf("unexpected ppdrama config: %#v", got)
	}
}
