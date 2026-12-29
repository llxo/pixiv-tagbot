package sampler

import (
	"math/rand"
	"testing"

	"pixiv-tagbot/internal/model"
)

func TestPickRespectsCountAndUniqueness(t *testing.T) {
	works := []model.Artwork{
		{ID: 1, BookmarkCount: 10},
		{ID: 2, BookmarkCount: 20},
		{ID: 3, BookmarkCount: 30},
		{ID: 4, BookmarkCount: 40},
	}
	got := Pick(works, 3, WeightBookmarks, rand.New(rand.NewSource(1)))
	if len(got) != 3 {
		t.Fatalf("len=%d want 3", len(got))
	}
	seen := map[int]bool{}
	for _, a := range got {
		if seen[a.ID] {
			t.Fatalf("duplicate artwork %d", a.ID)
		}
		seen[a.ID] = true
	}

	if got := Pick(works, 0, WeightBookmarks, nil); got != nil {
		t.Fatalf("n=0 should return nil, got %v", got)
	}
	if got := Pick(works, 10, WeightBookmarks, nil); len(got) != len(works) {
		t.Fatalf("n>len should return all %d, got %d", len(works), len(got))
	}
}

func TestPickBookmarkWeightingFavorsPopular(t *testing.T) {
	works := []model.Artwork{
		{ID: 1, BookmarkCount: 900},
		{ID: 2, BookmarkCount: 50},
		{ID: 3, BookmarkCount: 50},
	}
	first := 0
	for seed := int64(0); seed < 300; seed++ {
		got := Pick(works, 1, WeightBookmarks, rand.New(rand.NewSource(seed)))
		if got[0].ID == 1 {
			first++
		}
	}
	// Expected ≈ 900/1000 = 270/300; threshold leaves ample margin.
	if first < 230 {
		t.Fatalf("popular artwork selected only %d/300 times", first)
	}
}

func TestPickViewsAndZeroWeightFallback(t *testing.T) {
	works := []model.Artwork{
		{ID: 1, BookmarkCount: 999, ViewCount: 100},
		{ID: 2, BookmarkCount: 1, ViewCount: 500},
	}
	got := Pick(works, 1, WeightViews, rand.New(rand.NewSource(7)))
	if len(got) != 1 || got[0].ID != 2 {
		t.Fatalf("views weighting with seed 7 picked %+v, want ID 2", got)
	}

	zero := []model.Artwork{{ID: 10}, {ID: 11}}
	got = Pick(zero, 2, WeightBookmarks, rand.New(rand.NewSource(1)))
	if len(got) != 2 {
		t.Fatalf("zero-weight fallback should still pick all, got %d", len(got))
	}
	got = Pick(zero, 1, WeightUniform, rand.New(rand.NewSource(1)))
	if len(got) != 1 {
		t.Fatalf("uniform pick len=%d", len(got))
	}
}
