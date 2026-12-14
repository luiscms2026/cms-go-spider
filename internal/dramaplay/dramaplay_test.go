package dramaplay

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestParseRoundTripAndRejectsPlayURLJSON(t *testing.T) {
	ref := Ref{Resolver: "huangguo", ID: "7012", Ep: 3}
	got, ok := Parse(ref.Encode())
	if !ok || got != ref {
		t.Fatalf("round trip failed: %#v ok=%v", got, ok)
	}
	for _, text := range []string{"", `[{"playUrl":"https://x/playlist.m3u8","rztName":"1080P"}]`, `{"resolver":""}`, "https://x/a.m3u8"} {
		if _, ok := Parse(text); ok {
			t.Fatalf("expected %q not to parse as ref", text)
		}
	}
}

type countingResolver struct {
	calls int
	err   error
}

func (c *countingResolver) Resolve(_ context.Context, ref Ref) (string, error) {
	c.calls++
	if c.err != nil {
		return "", c.err
	}
	return "https://cdn/" + ref.ID + ".m3u8", nil
}

func TestRegistryCachesUntilTTLExpires(t *testing.T) {
	now := time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC)
	reg := NewRegistry()
	reg.now = func() time.Time { return now }
	res := &countingResolver{}
	reg.Register("hg", res, time.Minute)
	ref := Ref{Resolver: "hg", ID: "1", Ep: 1}

	for range 2 {
		if url, err := reg.Resolve(context.Background(), ref); err != nil || url != "https://cdn/1.m3u8" {
			t.Fatalf("unexpected resolve: %q %v", url, err)
		}
	}
	if res.calls != 1 {
		t.Fatalf("expected cached second call, got %d calls", res.calls)
	}
	now = now.Add(2 * time.Minute)
	if _, err := reg.Resolve(context.Background(), ref); err != nil {
		t.Fatal(err)
	}
	if res.calls != 2 {
		t.Fatalf("expected refresh after ttl, got %d calls", res.calls)
	}
}

func TestRegistryUnknownResolverAndErrorsAreNotCached(t *testing.T) {
	reg := NewRegistry()
	if _, err := reg.Resolve(context.Background(), Ref{Resolver: "nope", ID: "1"}); !errors.Is(err, ErrUnknownResolver) {
		t.Fatalf("expected ErrUnknownResolver, got %v", err)
	}
	res := &countingResolver{err: errors.New("boom")}
	reg.Register("hg", res, time.Minute)
	ref := Ref{Resolver: "hg", ID: "1"}
	_, _ = reg.Resolve(context.Background(), ref)
	_, _ = reg.Resolve(context.Background(), ref)
	if res.calls != 2 {
		t.Fatalf("errors must not be cached, got %d calls", res.calls)
	}
}
