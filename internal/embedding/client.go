// Package embedding turns text into vectors behind an Embedder interface so the
// backend can change without touching callers. Week 2 ships an OpenAI client
// and a deterministic offline fallback used when no API key is configured.
package embedding

import (
	"context"
	"os"
)

// Dimensions is the fixed embedding size, matching the memories.embedding
// column (vector(1536)) and OpenAI text-embedding-3-small.
const Dimensions = 1536

// Embedder produces a fixed-size vector for a piece of text.
type Embedder interface {
	// Embed returns the embedding for text.
	Embed(ctx context.Context, text string) ([]float32, error)
	// Dim returns the embedding dimensionality.
	Dim() int
}

// New selects an Embedder from the environment: the real OpenAI client when
// MEMGATE_OPENAI_API_KEY is set, otherwise a deterministic offline embedder so
// local development and the demo work without a key.
func New() Embedder {
	if key := os.Getenv("MEMGATE_OPENAI_API_KEY"); key != "" {
		return NewOpenAI(key)
	}
	return NewLocal()
}
