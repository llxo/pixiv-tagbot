package downloader

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDownloadWritesFileWithHeaders(t *testing.T) {
	var gotReferer, gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotReferer = r.Header.Get("Referer")
		gotUA = r.Header.Get("User-Agent")
		io.WriteString(w, "image-bytes")
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "nested", "page.jpg")
	if err := New().Download(context.Background(), srv.URL, dest); err != nil {
		t.Fatalf("Download: %v", err)
	}
	data, err := os.ReadFile(dest)
	if err != nil || string(data) != "image-bytes" {
		t.Fatalf("file content=%q err=%v", data, err)
	}
	if gotReferer != "https://www.pixiv.net/" || !strings.HasPrefix(gotUA, "PixivAndroidApp/") {
		t.Fatalf("headers referer=%q ua=%q", gotReferer, gotUA)
	}
}

func TestDownloadErrors(t *testing.T) {
	if err := New().Download(context.Background(), "  ", filepath.Join(t.TempDir(), "x")); err == nil {
		t.Fatal("empty URL should error")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	if err := New().Download(context.Background(), srv.URL, filepath.Join(t.TempDir(), "x")); err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("expected HTTP 404 error, got %v", err)
	}
}

func TestDownloadSegmentedUsesRangesAndPreservesContent(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789abcdef"), (1200*1024)/16) // 1.2MB > threshold
	var mu sync.Mutex
	var headCalls, rangeGets int
	var gotRanges []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if r.Method == http.MethodHead {
			headCalls++
		} else if rg := r.Header.Get("Range"); rg != "" {
			rangeGets++
			gotRanges = append(gotRanges, rg)
		}
		mu.Unlock()
		http.ServeContent(w, r, "big.bin", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "big.bin")
	if err := New().DownloadSegmented(context.Background(), srv.URL, dest); err != nil {
		t.Fatalf("DownloadSegmented: %v", err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("segmented content mismatch: len=%d err=%v", len(got), err)
	}
	mu.Lock()
	defer mu.Unlock()
	if headCalls != 1 || rangeGets != segmentedParts {
		t.Fatalf("headCalls=%d rangeGets=%d ranges=%v", headCalls, rangeGets, gotRanges)
	}
}

func TestDownloadSegmentedFallbackSmallOrUnsupported(t *testing.T) {
	// Small file: HEAD succeeds with ranges but size below threshold -> plain GET.
	small := []byte("small-image")
	var smallRanges int
	var smallGets int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			smallGets++
			if r.Header.Get("Range") != "" {
				smallRanges++
			}
		}
		http.ServeContent(w, r, "small.bin", time.Time{}, bytes.NewReader(small))
	}))
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "small.bin")
	if err := New().DownloadSegmented(context.Background(), srv.URL, dest); err != nil {
		t.Fatalf("small fallback: %v", err)
	}
	got, _ := os.ReadFile(dest)
	if !bytes.Equal(got, small) || smallGets != 1 || smallRanges != 0 {
		t.Fatalf("small fallback got=%q gets=%d ranges=%d", got, smallGets, smallRanges)
	}

	// Server without Accept-Ranges / HEAD support -> fallback plain GET.
	noRange := []byte("no-range-server-data")
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Length", "21")
			w.WriteHeader(http.StatusOK)
			return
		}
		io.WriteString(w, string(noRange))
	}))
	defer srv2.Close()
	dest2 := filepath.Join(t.TempDir(), "norange.bin")
	if err := New().DownloadSegmented(context.Background(), srv2.URL, dest2); err != nil {
		t.Fatalf("no-range fallback: %v", err)
	}
	got2, _ := os.ReadFile(dest2)
	if !bytes.Equal(got2, noRange) {
		t.Fatalf("no-range fallback content=%q", got2)
	}
}
