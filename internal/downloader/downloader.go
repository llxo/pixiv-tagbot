package downloader

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	pixivReferer = "https://www.pixiv.net/"
	pixivUA      = "PixivAndroidApp/5.0.234 (Android 11; Pixel 5)"
)

// fastTransport uses a tuned transport: HTTP/2, generous idle connection pool
// for concurrent page downloads, short dial/TLS timeouts and keep-alive.
var fastTransport = &http.Transport{
	Proxy: http.ProxyFromEnvironment,
	DialContext: (&net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}).DialContext,
	ForceAttemptHTTP2:     true,
	MaxIdleConns:          100,
	MaxIdleConnsPerHost:   20,
	IdleConnTimeout:       90 * time.Second,
	TLSHandshakeTimeout:   10 * time.Second,
	ExpectContinueTimeout: 1 * time.Second,
}

// Downloader downloads Pixiv image URLs with the required Referer header.
type Downloader struct {
	client *http.Client
}

// New creates a Downloader with the optimized transport and a 60 second total
// timeout so slow original downloads can finish while stalled connections fail.
func New() *Downloader {
	return &Downloader{client: &http.Client{Transport: fastTransport, Timeout: 60 * time.Second}}
}

const (
	segmentedThreshold int64 = 1024 * 1024 // only large originals benefit
	segmentedParts           = 2
)

type sectionWriter struct {
	w   io.WriterAt
	off int64
}

func (s *sectionWriter) Write(p []byte) (int, error) {
	n, err := s.w.WriteAt(p, s.off)
	s.off += int64(n)
	return n, err
}

func (d *Downloader) newRequest(ctx context.Context, method, rawURL string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create download request: %w", err)
	}
	req.Header.Set("Referer", pixivReferer)
	req.Header.Set("User-Agent", pixivUA)
	return req, nil
}

// ContentLength probes rawURL with HEAD and returns its size when advertised.
func (d *Downloader) ContentLength(ctx context.Context, rawURL string) (int64, bool) {
	if strings.TrimSpace(rawURL) == "" {
		return 0, false
	}
	req, err := d.newRequest(ctx, http.MethodHead, rawURL)
	if err != nil {
		return 0, false
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return 0, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength <= 0 {
		return 0, false
	}
	return resp.ContentLength, true
}

// Download fetches rawURL and writes it to destPath, creating parent directories.
func (d *Downloader) Download(ctx context.Context, rawURL, destPath string) error {
	if strings.TrimSpace(rawURL) == "" {
		return errors.New("download URL is empty")
	}
	req, err := d.newRequest(ctx, http.MethodGet, rawURL)
	if err != nil {
		return err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return fmt.Errorf("download request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed: HTTP %d", resp.StatusCode)
	}
	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create download directory: %w", err)
	}
	f, err := os.Create(destPath)
	if err != nil {
		return fmt.Errorf("create download file: %w", err)
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		os.Remove(destPath)
		return fmt.Errorf("write download file: %w", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(destPath)
		return fmt.Errorf("close download file: %w", err)
	}
	return nil
}

// DownloadSegmented downloads large files (>=1MB) with two concurrent HTTP
// Range requests when the server advertises byte-range support; this works
// around per-connection CDN throttling. Smaller files or unsupported servers
// transparently fall back to Download.
func (d *Downloader) DownloadSegmented(ctx context.Context, rawURL, destPath string) error {
	if strings.TrimSpace(rawURL) == "" {
		return errors.New("download URL is empty")
	}
	headReq, err := d.newRequest(ctx, http.MethodHead, rawURL)
	if err != nil {
		return err
	}
	headResp, err := d.client.Do(headReq)
	if err != nil {
		return d.Download(ctx, rawURL, destPath)
	}
	size := headResp.ContentLength
	acceptRanges := strings.Contains(strings.ToLower(headResp.Header.Get("Accept-Ranges")), "bytes")
	status := headResp.StatusCode
	_ = headResp.Body.Close()
	if status != http.StatusOK || !acceptRanges || size < segmentedThreshold {
		return d.Download(ctx, rawURL, destPath)
	}

	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create download directory: %w", err)
	}
	f, err := os.Create(destPath)
	if err != nil {
		return fmt.Errorf("create download file: %w", err)
	}
	if err := f.Truncate(size); err != nil {
		f.Close()
		os.Remove(destPath)
		return fmt.Errorf("preallocate download file: %w", err)
	}

	partSize := (size + segmentedParts - 1) / segmentedParts
	errCh := make(chan error, segmentedParts)
	var wg sync.WaitGroup
	for i := 0; i < segmentedParts; i++ {
		start := int64(i) * partSize
		if start >= size {
			continue
		}
		end := start + partSize - 1
		if end >= size {
			end = size - 1
		}
		wg.Add(1)
		go func(start, end int64) {
			defer wg.Done()
			req, err := d.newRequest(ctx, http.MethodGet, rawURL)
			if err != nil {
				errCh <- err
				return
			}
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
			resp, err := d.client.Do(req)
			if err != nil {
				errCh <- fmt.Errorf("segmented download request failed: %w", err)
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusOK {
				errCh <- fmt.Errorf("download failed: HTTP %d", resp.StatusCode)
				return
			}
			expect := end - start + 1
			sw := &sectionWriter{w: f, off: start}
			n, err := io.CopyN(sw, resp.Body, expect)
			if err != nil {
				errCh <- fmt.Errorf("write segmented download file: %w", err)
				return
			}
			if n != expect {
				errCh <- fmt.Errorf("segmented download length mismatch: got %d want %d", n, expect)
				return
			}
			errCh <- nil
		}(start, end)
	}
	wg.Wait()
	close(errCh)
	var firstErr error
	for e := range errCh {
		if e != nil && firstErr == nil {
			firstErr = e
		}
	}
	closeErr := f.Close()
	if firstErr != nil {
		os.Remove(destPath)
		return firstErr
	}
	if closeErr != nil {
		os.Remove(destPath)
		return fmt.Errorf("close download file: %w", closeErr)
	}
	return nil
}
