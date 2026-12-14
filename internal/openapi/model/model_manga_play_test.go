package model

import (
	"strings"
	"testing"
)

func TestComicChapterContentToMaccmsPlayPart(t *testing.T) {
	jsonIn := `{"total":2,"per_page":8,"current_page":1,"last_page":1,"data":[{"image":"https://a.example/1.jpg","image_url":"1.jpg"},{"image":"https://a.example/2.jpg","image_url":"2.jpg"}],"has_more":false}`
	got := comicChapterContentToMaccmsPlayPart("comic", jsonIn)
	want := "https://a.example/1.jpg,https://a.example/2.jpg"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if comicChapterContentToMaccmsPlayPart("novel", "data/x.txt") != "data/x.txt" {
		t.Fatal("novel should pass through")
	}
}

func TestBuildMangaPlayURL_FlattensComicJSON(t *testing.T) {
	chJSON := `{"total":1,"data":[{"image":"https://cdn/z.png","image_url":"z.png"}],"has_more":false}`
	rows := []ChapterRow{
		{Type: "comic", ChapterName: "第1话", Content: chJSON},
		{Type: "comic", ChapterName: "第2话", Content: `{"total":1,"data":[{"image":"https://cdn/w.png"}],"has_more":false}`},
	}
	_, play, _, _ := BuildMangaPlayURL(rows)
	if !strings.Contains(play, "第1话$https://cdn/z.png") {
		t.Fatalf("unexpected play url: %s", play)
	}
	if !strings.Contains(play, "#第2话$https://cdn/w.png") {
		t.Fatalf("unexpected play url: %s", play)
	}
	if strings.Contains(play, `"total"`) {
		t.Fatalf("JSON should not appear in play url: %s", play)
	}
}

func TestBuildMangaPlayURLKeepsVideoEpisodeURLs(t *testing.T) {
	_, got, _, _ := BuildMangaPlayURL([]ChapterRow{
		{Type: "comic", ChapterName: "预告", Content: "https://v.test/1250/playlist.m3u8"},
		{Type: "comic", ChapterName: "第1集", Content: ""},
	})
	if got != "预告$https://v.test/1250/playlist.m3u8#第1集$" {
		t.Fatalf("unexpected play url %q", got)
	}
}
