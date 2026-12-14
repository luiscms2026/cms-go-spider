package cmd

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"maccms_spider/internal/config"
	"maccms_spider/internal/dramaplay"
)

func TestCommandFromArgs(t *testing.T) {
	tests := []struct {
		args []string
		want Command
	}{
		{[]string{"maccms_spider", "create"}, CommandCreate},
		{[]string{"maccms_spider", "init"}, CommandInit},
		{[]string{"maccms_spider", "start"}, CommandStart},
		{[]string{"maccms_spider", "serve"}, CommandServe},
		{[]string{"maccms_spider", "openapi"}, CommandOpenAPI},
		{[]string{"maccms_spider", "strip-cover-urls"}, CommandStripCoverURLs},
		{[]string{"maccms_spider", "migrate-drama"}, CommandMigrateDrama},
		{[]string{"maccms_spider"}, CommandHelp},
		{[]string{"maccms_spider", "unknown"}, CommandHelp},
	}

	for _, tt := range tests {
		if got := CommandFromArgs(tt.args); got != tt.want {
			t.Fatalf("CommandFromArgs(%v) = %q, want %q", tt.args, got, tt.want)
		}
	}
}

func TestNextDailyRunAtOne(t *testing.T) {
	loc := time.FixedZone("test", 8*60*60)
	tests := []struct {
		now  time.Time
		want time.Time
	}{
		{
			now:  time.Date(2026, 5, 19, 0, 30, 0, 0, loc),
			want: time.Date(2026, 5, 19, 1, 0, 0, 0, loc),
		},
		{
			now:  time.Date(2026, 5, 19, 1, 0, 0, 0, loc),
			want: time.Date(2026, 5, 20, 1, 0, 0, 0, loc),
		},
		{
			now:  time.Date(2026, 5, 19, 23, 30, 0, 0, loc),
			want: time.Date(2026, 5, 20, 1, 0, 0, 0, loc),
		},
	}

	for _, tt := range tests {
		if got := nextDailyRunAtOne(tt.now); !got.Equal(tt.want) {
			t.Fatalf("nextDailyRunAtOne(%s) = %s, want %s", tt.now, got, tt.want)
		}
	}
}

func TestRunStartSchedulerRunsIncrementalOnStartup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	collector := &fakeStartupCollector{cancel: cancel}

	if err := runStartScheduler(ctx, collector); err != nil {
		t.Fatal(err)
	}
	if collector.startCalls != 0 {
		t.Fatalf("expected full collection not to run, got %d calls", collector.startCalls)
	}
	if collector.incrementalCalls != 1 {
		t.Fatalf("expected startup incremental collection once, got %d calls", collector.incrementalCalls)
	}
}

func TestRunOpenAPILoadsConfigInsteadOfReturningNotImplemented(t *testing.T) {
	t.Chdir(t.TempDir())

	err := Run(context.Background(), []string{"maccms_spider", "openapi"})

	if err == nil {
		t.Fatal("expected config load error")
	}
	if strings.Contains(err.Error(), "not implemented") {
		t.Fatalf("openapi command should be wired, got %v", err)
	}
}

type fakeStartupCollector struct {
	startCalls       int
	incrementalCalls int
	cancel           context.CancelFunc
}

func (c *fakeStartupCollector) Start(context.Context) error {
	c.startCalls++
	return errors.New("full collection should not run on scheduler startup")
}

func (c *fakeStartupCollector) StartIncremental(context.Context) error {
	c.incrementalCalls++
	c.cancel()
	return nil
}

func TestRunConcurrentlyKeepsOtherTasksRunningOnError(t *testing.T) {
	otherDone := make(chan struct{})
	err := runConcurrently(context.Background(),
		namedTask{"bad", func(context.Context) error { return errors.New("boom") }},
		namedTask{"good", func(context.Context) error {
			time.Sleep(20 * time.Millisecond)
			close(otherDone)
			return nil
		}},
	)
	select {
	case <-otherDone:
	default:
		t.Fatal("expected the healthy task to finish")
	}
	if err == nil || !strings.Contains(err.Error(), "bad: boom") {
		t.Fatalf("expected joined error from failing task, got %v", err)
	}
}

func TestNewDramaPlayRegistryAlwaysSignsPPDrama(t *testing.T) {
	cfg := config.Default()
	cfg.API.Drama.XJMH.Types = config.DefaultXJMHDramaTypes
	ctx := context.Background()
	// PP短剧 签名器无需源站配置，始终可用。
	pp, err := newDramaPlayRegistry(cfg).Resolve(ctx, dramaplay.Ref{Resolver: dramaplay.PPDramaResolver, ID: "https://cdn.example/a/playlist.m3u8"})
	if err != nil || !strings.Contains(pp, "?sign=") {
		t.Fatalf("expected signed pp url, got %q %v", pp, err)
	}
	if _, err := newDramaPlayRegistry(cfg).Resolve(ctx, dramaplay.Ref{Resolver: "huangguo2", ID: "1"}); !errors.Is(err, dramaplay.ErrUnknownResolver) {
		t.Fatalf("expected huangguo unregistered without url, got %v", err)
	}

}
