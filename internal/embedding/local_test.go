package embedding

import (
	"context"
	"math"
	"testing"
)

func TestLocalDimAndDeterminism(t *testing.T) {
	e := NewLocal()
	if e.Dim() != Dimensions {
		t.Fatalf("Dim() = %d, want %d", e.Dim(), Dimensions)
	}
	a, err := e.Embed(context.Background(), "customer prefers email contact")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := e.Embed(context.Background(), "customer prefers email contact")
	if len(a) != Dimensions {
		t.Fatalf("len = %d, want %d", len(a), Dimensions)
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("embedding not deterministic at index %d", i)
		}
	}
}

func TestLocalSharedWordsAreCloser(t *testing.T) {
	e := NewLocal()
	ctx := context.Background()
	base, _ := e.Embed(ctx, "customer prefers email contact")
	similar, _ := e.Embed(ctx, "the customer likes email")
	different, _ := e.Embed(ctx, "invoice payment overdue balance")

	simScore := cosine(base, similar)
	diffScore := cosine(base, different)
	if simScore <= diffScore {
		t.Errorf("expected shared-word text to score higher: shared=%.3f unrelated=%.3f", simScore, diffScore)
	}
}

func TestLocalEmptyTextIsZero(t *testing.T) {
	e := NewLocal()
	v, _ := e.Embed(context.Background(), "")
	for _, f := range v {
		if f != 0 {
			t.Fatal("empty text should produce a zero vector")
		}
	}
}

// cosine is a test helper computing cosine similarity of two unit-ish vectors.
func cosine(a, b []float32) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}
