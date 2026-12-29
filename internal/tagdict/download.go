package tagdict

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
)

const maxDownloadBytes = 128 << 20

type sourceRow struct {
	Name   string `json:"name"`
	CNName string `json:"cn_name"`
	Posts  int    `json:"posts"`
}

// Download fetches the latest Pixiv tag translation JSON and converts it into
// compact dictionary entries sorted by post count.
func Download(ctx context.Context, client *http.Client, url string) ([]Entry, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("create dictionary request: %w", err)
	}
	req.Header.Set("User-Agent", "pixiv-tagbot")
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request dictionary: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download dictionary: HTTP %d", resp.StatusCode)
	}
	dec := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, maxDownloadBytes))
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("read dictionary: %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '[' {
		return nil, errors.New("dictionary root is not an array")
	}
	entries := make([]Entry, 0, 1024)
	for dec.More() {
		var row sourceRow
		if err := dec.Decode(&row); err != nil {
			return nil, fmt.Errorf("parse dictionary: %w", err)
		}
		name := strings.TrimSpace(row.Name)
		cn := strings.TrimSpace(row.CNName)
		if name == "" || cn == "" {
			continue
		}
		entries = append(entries, Entry{Name: name, CNName: cn, Posts: row.Posts})
	}
	if _, err := dec.Token(); err != nil {
		return nil, fmt.Errorf("read dictionary: %w", err)
	}
	if len(entries) == 0 {
		return nil, errors.New("dictionary is empty")
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Posts > entries[j].Posts })
	return entries, nil
}
