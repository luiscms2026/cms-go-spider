package storage

import (
	"context"
	"errors"
	"fmt"
)

const (
	TypeLocal = "local"
	TypeCloud = "cloud"

	KindBookCover    = "book_cover"
	KindChapterCover = "chapter_cover"
	KindComicContent = "comic_content"
	KindNovelContent = "novel_content"

	defaultRoot     = "data/uploads"
	defaultMaxBytes = 20 * 1024 * 1024
)

var (
	ErrCloudNotImplemented = errors.New("cloud storage is not implemented")
	ErrInvalidRequest      = errors.New("invalid storage request")
	// ErrEmptyContent 表示源站返回了空内容（如签名过期仍返回 200），不落盘，留给调用方重试。
	ErrEmptyContent = errors.New("empty content from source")
)

// Config controls where downloaded assets are stored and how async workers run.
type Config struct {
	Type         string      `json:"type"`
	AsyncWorkers int         `json:"async_workers"`
	QueueSize    int         `json:"queue_size"`
	Local        LocalConfig `json:"local"`
	Cloud        CloudConfig `json:"cloud"`
}

// LocalConfig stores assets on the local filesystem.
type LocalConfig struct {
	Root         string `json:"root"`
	PublicPrefix string `json:"public_prefix"`
	MaxBytes     int64  `json:"max_bytes"`
}

// CloudConfig reserves cloud upload settings for a later implementation.
type CloudConfig struct {
	Provider string `json:"provider"`
	Bucket   string `json:"bucket"`
	Endpoint string `json:"endpoint"`
}

type SaveRequest struct {
	SourceURL string
	Kind      string
	BookID    string
	ChapterID string
}

type FetchResult struct {
	Data        []byte
	ContentType string
	FinalURL    string
}

type Fetcher interface {
	Fetch(ctx context.Context, sourceURL string, maxBytes int64) (FetchResult, error)
}

type Store interface {
	SaveFromURL(ctx context.Context, req SaveRequest) (string, error)
	SavePlaintext(ctx context.Context, req SaveRequest, data []byte) (string, error)
}

func DefaultConfig() Config {
	return Config{
		Type:         TypeLocal,
		AsyncWorkers: 5,
		QueueSize:    1000,
		Local: LocalConfig{
			Root:     defaultRoot,
			MaxBytes: defaultMaxBytes,
		},
	}
}

func ApplyDefaults(cfg *Config) {
	def := DefaultConfig()
	if cfg.Type == "" {
		cfg.Type = def.Type
	}
	if cfg.AsyncWorkers <= 0 {
		cfg.AsyncWorkers = def.AsyncWorkers
	}
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = def.QueueSize
	}
	if cfg.Local.Root == "" {
		cfg.Local.Root = def.Local.Root
	}
	if cfg.Local.MaxBytes <= 0 {
		cfg.Local.MaxBytes = def.Local.MaxBytes
	}
}

func NewStore(cfg Config, fetcher Fetcher) (Store, error) {
	ApplyDefaults(&cfg)
	switch cfg.Type {
	case TypeLocal:
		if fetcher == nil {
			return nil, fmt.Errorf("local storage fetcher is required")
		}
		return NewLocalStore(cfg.Local, fetcher), nil
	case TypeCloud:
		return NewCloudStore(cfg.Cloud), nil
	default:
		return nil, fmt.Errorf("unsupported storage type: %s", cfg.Type)
	}
}
