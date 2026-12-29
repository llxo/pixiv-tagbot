package history

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"pixiv-tagbot/internal/model"
)

func TestLoadMissingAndRecordReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "history.json")
	s, err := Load(path)
	if err != nil {
		t.Fatalf("Load missing: %v", err)
	}
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	if err := s.RecordSent([]int{101, 202}, now); err != nil {
		t.Fatalf("RecordSent: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("history file not written: %v", err)
	}

	s2, err := Load(path)
	if err != nil {
		t.Fatalf("Load existing: %v", err)
	}
	got, ok := s2.LastSent(101)
	if !ok || !got.Equal(now) {
		t.Fatalf("LastSent(101)=%v,%v want %v,true", got, ok, now)
	}
}

func TestSplitRecentAndOldestOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	s, _ := Load(path)
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	day := 24 * time.Hour

	// 1 sent 2 days ago (recent), 2 sent 20 days ago (recent, older), 3 sent 40 days ago (old -> eligible), 4 never sent
	if err := s.RecordSent([]int{1}, now.Add(-2*day)); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordSent([]int{2}, now.Add(-20*day)); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordSent([]int{3}, now.Add(-40*day)); err != nil {
		t.Fatal(err)
	}
	works := []model.Artwork{{ID: 1}, {ID: 2}, {ID: 3}, {ID: 4}}
	eligible, recent := s.SplitRecent(works, now, 30)
	if len(eligible) != 2 || eligible[0].ID != 3 || eligible[1].ID != 4 {
		t.Fatalf("eligible=%v want IDs 3,4", ids(eligible))
	}
	if len(recent) != 2 || recent[0].ID != 2 || recent[1].ID != 1 {
		t.Fatalf("recent=%v want oldest-first IDs 2,1", ids(recent))
	}

	disabledEligible, disabledRecent := s.SplitRecent(works, now, 0)
	if len(disabledEligible) != 4 || len(disabledRecent) != 0 {
		t.Fatalf("dedupe=0 should make all eligible")
	}
}

func TestPrune(t *testing.T) {
	s, _ := Load("")
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	_ = s.RecordSent([]int{1, 2}, now.Add(-10*day))
	_ = s.RecordSent([]int{3}, now.Add(-40*day))
	if removed := s.Prune(now, 30); removed != 1 {
		t.Fatalf("removed=%d want 1", removed)
	}
	if _, ok := s.LastSent(3); ok {
		t.Fatal("old entry should be pruned")
	}
	if _, ok := s.LastSent(1); !ok {
		t.Fatal("fresh entry should remain")
	}
	if s.IsRecent(3, now, 30) {
		t.Fatal("pruned ID should not be recent")
	}
}

func ids(works []model.Artwork) []int {
	out := make([]int, len(works))
	for i, w := range works {
		out[i] = w.ID
	}
	return out
}
