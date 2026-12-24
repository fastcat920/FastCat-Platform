package supportai

import (
	"fastcat.local/platform/api"
	"math"
	"sort"
)

// Cosine rejects unusable vectors instead of returning NaN to the JSON encoder.
func Cosine(a, b []float32) (float64, bool) {
	if len(a) != len(b) || len(a) == 0 {
		return 0, false
	}
	var aa, bb, ab float64
	for i, x := range a {
		u, v := float64(x), float64(b[i])
		aa += u * u
		bb += v * v
		ab += u * v
	}
	if aa == 0 || bb == 0 {
		return 0, false
	}
	x := ab / math.Sqrt(aa*bb)
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return 0, false
	}
	return max(-1, min(1, x)), true
}

// Fuse combines keyword and vector rankings by document and chunk. Neither
// raw BM25 scores nor vector magnitudes are comparable across different models.
func Fuse(limit int, rankings ...[]api.KnowledgeMatch) []api.KnowledgeMatch {
	type key struct {
		id   string
		part int
	}
	seen := make(map[key]int)
	hits := []api.KnowledgeMatch{}
	for _, list := range rankings {
		for i, row := range list {
			k := key{row.Document, row.Chunk}
			n, ok := seen[k]
			if !ok {
				n = len(hits)
				seen[k] = n
				row.Score = 0
				hits = append(hits, row)
			}
			hits[n].Score += 1 / float64(61+i)
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	if len(hits) > 0 {
		peak := hits[0].Score
		for i := range hits {
			hits[i].Score = math.Round(hits[i].Score/peak*10000) / 10000
		}
	}
	return hits[:min(limit, len(hits))]
}
