package sampler

import (
	"math/rand"

	"pixiv-tagbot/internal/model"
)

const (
	WeightBookmarks = "bookmarks"
	WeightViews     = "views"
	WeightUniform   = "uniform"
)

// Weight returns the sampling weight of an artwork for the given mode.
func Weight(a model.Artwork, mode string) float64 {
	switch mode {
	case WeightViews:
		if a.ViewCount > 0 {
			return float64(a.ViewCount)
		}
		return 0
	case WeightUniform:
		return 1
	default: // WeightBookmarks
		if a.BookmarkCount > 0 {
			return float64(a.BookmarkCount)
		}
		return 0
	}
}

// Pick performs weighted sampling without replacement.
// If mode is bookmarks/views and every remaining candidate has zero weight,
// it falls back to uniform sampling so that valid low-metric candidates are
// still selectable. Returned order is the sampling order.
func Pick(works []model.Artwork, n int, mode string, rng *rand.Rand) []model.Artwork {
	if n <= 0 || len(works) == 0 {
		return nil
	}
	if rng == nil {
		rng = rand.New(rand.NewSource(rand.Int63()))
	}
	if n > len(works) {
		n = len(works)
	}

	pool := make([]model.Artwork, len(works))
	copy(pool, works)
	out := make([]model.Artwork, 0, n)

	for len(out) < n {
		total := 0.0
		for _, a := range pool {
			total += Weight(a, mode)
		}
		idx := 0
		if total <= 0 {
			idx = rng.Intn(len(pool))
		} else {
			x := rng.Float64() * total
			var acc float64
			for i, a := range pool {
				acc += Weight(a, mode)
				if x < acc {
					idx = i
					break
				}
				idx = i
			}
		}
		out = append(out, pool[idx])
		pool = append(pool[:idx], pool[idx+1:]...)
	}
	return out
}
