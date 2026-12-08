package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"golang.org/x/image/font/gofont/goregular"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestOfficialFontDownloaderRejectsWrongContentAndHTTPStatus(t *testing.T) {
	content := goregular.TTF
	digest := sha256.Sum256(content)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Referer") != alibabaOfficialPage {
			http.Error(w, "wrong referer", 403)
			return
		}
		if r.URL.Path == "/bad" {
			http.Error(w, "no font", 403)
			return
		}
		if r.URL.Path == "/wrong" {
			w.Write([]byte("bogus"))
			return
		}
		w.Write(content)
	}))
	defer server.Close()
	client := server.Client()
	for _, tt := range []struct {
		name, path string
		hash       string
		size       int64
		ok         bool
	}{
		{"valid", "/valid", hex.EncodeToString(digest[:]), int64(len(content)), true},
		{"corrupt", "/wrong", hex.EncodeToString(digest[:]), int64(len(content)), false},
		{"bad-status", "/bad", hex.EncodeToString(digest[:]), int64(len(content)), false},
		{"bad-hash", "/valid", hex.EncodeToString(make([]byte, 32)), int64(len(content)), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			file, err := os.CreateTemp(t.TempDir(), "font-*.ttf")
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			err = downloadAlibabaFont(context.Background(), client, alibabaOfficialFont{file: "fixture.ttf", url: server.URL + tt.path, digest: tt.hash, size: tt.size}, file)
			if tt.ok != (err == nil) {
				t.Fatalf("download error=%v expected ok=%v", err, tt.ok)
			}
		})
	}
}
func TestOfficialFontInstallerRefusesInvalidPaths(t *testing.T) {
	client := &http.Client{}
	font := officialPuHuiTi[0]
	if err := installAlibabaFonts(context.Background(), "relative-path", client, []alibabaOfficialFont{font}); err == nil {
		t.Fatal("relative install accepted")
	}
	root := t.TempDir()
	file := filepath.Join(root, font.file)
	if err := os.WriteFile(file, []byte("spoofed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := installAlibabaFonts(context.Background(), root, client, []alibabaOfficialFont{font}); err == nil {
		t.Fatal("tampered existing font was overwritten")
	}
	raw, err := os.ReadFile(file)
	if err != nil || string(raw) != "spoofed" {
		t.Fatal("existing font was changed")
	}
}
func TestDefaultComposeFontUsesOriginalInstalledFamily(t *testing.T) {
	path := os.Getenv("GOFIG_TEST_ALIBABA_FONT_DIR")
	if path == "" {
		t.Skip("set GOFIG_TEST_ALIBABA_FONT_DIR to a private official TTF installation")
	}
	t.Setenv("GOFIG_FONT_DIR", path)
	if got := defaultComposeFont(); got != "Alibaba PuHuiTi 3.0" {
		t.Fatalf("default font=%q", got)
	}
	for _, asset := range officialPuHuiTi {
		if err := verifyAlibabaFont(filepath.Join(path, asset.file), asset); err != nil {
			t.Fatal(err)
		}
	}
}
