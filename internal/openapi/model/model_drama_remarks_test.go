package model

import "testing"

func TestDramaAvailableRemarks(t *testing.T) {
	cases := []struct {
		available, total, status int64
		want                     string
	}{
		{3, 3, 1, "全3集"},
		{1, 3, 1, "更新至1集"},
		{2, 5, 0, "更新至2集"},
		{5, 5, 0, "更新至5集"},
		{1, 1, 1, "正片"},
		{0, 3, 1, "全3集"},
		{4, 3, 0, "更新至4集"},
		{4, 3, 1, "全4集"},
	}
	for _, c := range cases {
		if got := DramaAvailableRemarks(c.available, c.total, c.status); got != c.want {
			t.Errorf("DramaAvailableRemarks(%d,%d,%d)=%q, want %q", c.available, c.total, c.status, got, c.want)
		}
	}
}

func TestVodPlayURLEpisodes(t *testing.T) {
	cases := map[string]int64{
		"":              0,
		"第1集$a":         1,
		"第1集$a#第2集$b":   2,
		"第1集$a##第2集$b#": 2,
	}
	for in, want := range cases {
		if got := VodPlayURLEpisodes(in); got != want {
			t.Errorf("VodPlayURLEpisodes(%q)=%d, want %d", in, got, want)
		}
	}
}
