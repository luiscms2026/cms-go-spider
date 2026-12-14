package model

import (
	"strings"
	"testing"
)

func TestBuildArtDetailFromChapters(t *testing.T) {
	chapters := []ChapterRow{
		{ChapterName: "第一章", Score: "A"},
		{ChapterName: "第二章", Score: "B"},
	}
	title, note, content := BuildArtDetailFromChapters(chapters, []string{"正文一", "正文二"})
	if title != "第一章$$$第二章" {
		t.Fatalf("title: got %q", title)
	}
	if note != "A$$$B" {
		t.Fatalf("note: got %q", note)
	}
	if content != "正文一$$$正文二" {
		t.Fatalf("content: got %q", content)
	}
}

func TestSanitizeArtSegmentStripsSeparator(t *testing.T) {
	got := sanitizeArtSegment("bad$$$part")
	if got != "bad part" {
		t.Fatalf("got %q", got)
	}
}

func TestLeadingContiguousChaptersCutsAtGap(t *testing.T) {
	chapters := []ChapterRow{{Sequence: 1}, {Sequence: 2}, {Sequence: 3}, {Sequence: 769}, {Sequence: 770}}
	got := LeadingContiguousChapters(chapters)
	if len(got) != 3 || got[2].Sequence != 3 {
		t.Fatalf("got %+v", got)
	}
}

func TestLeadingContiguousChaptersKeepsAllWithoutSequence(t *testing.T) {
	chapters := []ChapterRow{{Sequence: 1}, {Sequence: 0}, {Sequence: 9}}
	if got := LeadingContiguousChapters(chapters); len(got) != 3 {
		t.Fatalf("got %+v", got)
	}
}

func TestIsNovelPlaceholderBody(t *testing.T) {
	cases := map[string]bool{
		"**【本章节暂时没有内容，请尝试继续阅读下一章，或者稍等一下":  true,
		"（本内容为评论内容，无须理会，请继续阅读下一章节）":       true,
		"<p>八月份没有断更，求9月保底月票</p>":          true,
		"第1章 忍著<br><br>“本台最新消息，凌晨两点二十分":   false,
		strings.Repeat("正文", 200) + "求月票": false,
	}
	for body, want := range cases {
		if got := IsNovelPlaceholderBody(body); got != want {
			t.Errorf("IsNovelPlaceholderBody(%q) = %v, want %v", body[:min(len(body), 40)], got, want)
		}
	}
}
