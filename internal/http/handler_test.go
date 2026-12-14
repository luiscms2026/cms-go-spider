package http

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCollectEndpointCallsCollector(t *testing.T) {
	collector := &fakeCollector{}
	req := httptest.NewRequest(http.MethodPost, "/collect", bytes.NewBufferString(`{"type":"comic","book_id":"book-1","chapter_id":"chapter-1"}`))
	rec := httptest.NewRecorder()

	NewHandler(collector).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if collector.typ != "comic" || collector.bookID != "book-1" || collector.chapterID != "chapter-1" {
		t.Fatalf("unexpected collect args: %#v", collector)
	}
}

func TestCollectEndpointRejectsMissingBookID(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/collect", bytes.NewBufferString(`{"type":"comic"}`))
	rec := httptest.NewRecorder()

	NewHandler(&fakeCollector{}).ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}

func TestCollectEndpointReturnsCollectorError(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/collect", bytes.NewBufferString(`{"type":"comic","book_id":"book-1"}`))
	rec := httptest.NewRecorder()

	NewHandler(&fakeCollector{err: errors.New("collect failed")}).ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", rec.Code)
	}
}

type fakeCollector struct {
	typ       string
	bookID    string
	chapterID string
	err       error
}

func (f *fakeCollector) CollectOne(_ context.Context, typ, bookID, chapterID string) error {
	f.typ = typ
	f.bookID = bookID
	f.chapterID = chapterID
	return f.err
}
