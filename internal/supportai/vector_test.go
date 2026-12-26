package supportai

import (
	"fastcat.local/platform/api"
	"math"
	"testing"
)

func TestAIVectorRank(t *testing.T) {
	if _, ok := Cosine([]float32{1}, []float32{1, 0}); ok {
		t.Error("accepted dimension mismatch")
	}
	for _, x := range []float32{0, float32(math.Inf(1)), float32(math.NaN())} {
		if _, ok := Cosine([]float32{x}, []float32{1}); ok {
			t.Error("accepted unusable vector")
		}
	}
	x, ok := Cosine([]float32{1, 0}, []float32{3, 4})
	if !ok || math.Abs(x-0.6) > 0.001 {
		t.Error("wrong cosine")
	}
	a := api.KnowledgeMatch{Document: "a", Chunk: 1}
	b := api.KnowledgeMatch{Document: "b", Chunk: 1}
	c := api.KnowledgeMatch{Document: "a", Chunk: 2}
	hits := Fuse(3, []api.KnowledgeMatch{a, b}, []api.KnowledgeMatch{c, b})
	if len(hits) != 3 || hits[0].Document != "b" || hits[0].Score != 1 || hits[2].Chunk != 2 {
		t.Error("reciprocal rank fusion")
	}
}
