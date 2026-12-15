package handlers

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestStorePhotoGoesByContent(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []struct {
		what    string
		content []byte
		ext     string
	}{
		{"JPEG", []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00"), ".jpg"},
		{"PNG", []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), ".png"},
		{"GIF", []byte("GIF89a\x01\x00\x01\x00"), ".gif"},
		{"WebP", []byte("RIFF\x24\x00\x00\x00WEBPVP8 "), ".webp"},
	} {
		name, err := storePhoto(dir, "feedings-7", bytes.NewReader(c.content))
		if err != nil {
			t.Errorf("%s: %v", c.what, err)
			continue
		}
		if !regexp.MustCompile(`^feedings-7-[0-9a-f]{16}` + regexp.QuoteMeta(c.ext) + `$`).MatchString(name) {
			t.Errorf("%s stored as %q", c.what, name)
		}
		if !isPhotoName(name) {
			t.Errorf("%q would not be served", name)
		}
		stored, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !bytes.Equal(stored, c.content) {
			t.Errorf("%s: stored content differs (%v)", c.what, err)
		}
	}
	kept, _ := os.ReadDir(dir)

	for what, content := range map[string][]byte{
		"HTML":       []byte("<!DOCTYPE html><html><script>alert(1)</script></html>"),
		"SVG":        []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`),
		"plain text": []byte("hello"),
		"a script":   []byte("#!/bin/sh\necho hi\n"),
		"PDF":        []byte("%PDF-1.7\n"),
		"BMP":        []byte("BM\x00\x00\x00\x00\x00\x00\x00\x00"),
		"nothing":    nil,
	} {
		if _, err := storePhoto(dir, "feedings-7", bytes.NewReader(content)); !errors.Is(err, errNotAnImage) {
			t.Errorf("%s: got %v, want a refusal", what, err)
		}
	}
	// Refused uploads leave nothing behind, hidden files included.
	if after, _ := os.ReadDir(dir); len(after) != len(kept) {
		t.Errorf("the photos directory went from %d to %d files", len(kept), len(after))
	}
}

func TestIsPhotoName(t *testing.T) {
	for _, name := range []string{"a.jpg", "a.JPEG", "My Photo (1).png", "a..b.gif", "ünï.webp", "feedings-1-0123456789abcdef.jpg"} {
		if !isPhotoName(name) {
			t.Errorf("%q is a photo name", name)
		}
	}
	for _, name := range []string{
		"", ".", "..", ".hidden.jpg", ".thumbs", "a", "a.txt", "a.jpg.txt", "a.html", "a.svg",
		"sub/a.jpg", "../a.jpg", `..\a.jpg`, `sub\a.jpg`, "/abs/a.jpg", "a.jpg/", "a\x00.jpg", "a\n.jpg",
	} {
		if isPhotoName(name) {
			t.Errorf("%q is not a photo name", name)
		}
	}
}

// The router hands the file name over escaped when the request path carries
// escapes it would not have produced itself, and unescaped otherwise.
func TestRequestedPhoto(t *testing.T) {
	for _, c := range []struct {
		target string
		name   string
		ok     bool
	}{
		{"/api/media/photos/a.jpg", "a.jpg", true},
		{"/api/media/a.jpg", "a.jpg", true},
		{"/api/media/photos/a%20b.jpg", "a b.jpg", true},
		{"/api/media/photos/a%20(1).jpg", "a (1).jpg", true},
		{"/api/media/photos/a%2Bb.jpg", "a+b.jpg", true},
		{"/api/media/photos/a+b.jpg", "a+b.jpg", true},
		{"/api/media/photos/100%25.jpg", "100%.jpg", true},
		{"/api/media/photos/%C3%BC.jpg", "ü.jpg", true},
		{"/api/media/photos/..%2Fa.jpg", "", false},
		{"/api/media/photos/sub%2Fa.jpg", "", false},
		{"/api/media/photos/sub/a.jpg", "", false},
		{"/api/media/photos/.thumbs/thumb/a.jpg", "", false},
		{"/api/media/photos/a.jpg%00", "", false},
		{"/api/media/photos/a.txt", "", false},
		{"/api/media/photos/", "", false},
	} {
		var name string
		var ok bool
		r := chi.NewRouter()
		r.Get("/api/media/*", func(w http.ResponseWriter, req *http.Request) {
			name, ok = requestedPhoto(req)
		})
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, c.target, nil))
		if ok != c.ok || (ok && name != c.name) {
			t.Errorf("GET %s: got %q %v, want %q %v", c.target, name, ok, c.name, c.ok)
		}
	}
}

// What the database calls a photo is not trusted when it comes to deleting.
// (The lookups a valid name leads to need a database; see the router tests.)
func TestDiscardPhotoRefusesPaths(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "photos")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	canary := filepath.Join(base, "canary.jpg")
	if err := os.WriteFile(canary, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../canary.jpg", canary, `..\canary.jpg`, "", ".", "..", "photos/../../canary.jpg"} {
		// No database: a name that got past the check would panic here.
		discardPhoto(nil, dir, name, true)
		discardPhoto(nil, dir, name, false)
	}
	if _, err := os.Stat(canary); err != nil {
		t.Fatal("a file outside the photos directory was removed")
	}
}
