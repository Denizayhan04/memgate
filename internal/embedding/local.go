package embedding

import (
	"context"
	"hash/fnv"
	"math"
	"strings"
	"unicode"
)

// Local is a deterministic, dependency-free embedder for offline development
// and the demo. It uses feature hashing over word tokens: texts that share
// words land near each other, and identical text yields an identical vector.
// It is NOT semantic — use OpenAI for real similarity.
type Local struct{}

// NewLocal returns a Local embedder.
func NewLocal() *Local { return &Local{} }

// Dim reports the embedding dimensionality.
func (l *Local) Dim() int { return Dimensions }

// Embed returns a deterministic hashed embedding for text.
func (l *Local) Embed(_ context.Context, text string) ([]float32, error) {
	vec := make([]float32, Dimensions)
	for _, token := range tokenize(text) {
		idx, sign := hashToken(token)
		vec[idx] += sign
	}
	normalize(vec)
	return vec, nil
}

// tokenize splits text into lowercase alphanumeric word tokens.
func tokenize(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// hashToken maps a token to a dimension index and a +1/-1 sign.
func hashToken(token string) (int, float32) {
	h := fnv.New32a()
	_, _ = h.Write([]byte(token))
	sum := h.Sum32()
	idx := int(sum % Dimensions)
	sign := float32(1)
	if sum&1 == 1 {
		sign = -1
	}
	return idx, sign
}

// normalize scales vec to unit L2 length in place (no-op for a zero vector).
func normalize(vec []float32) {
	var sumSquares float64
	for _, f := range vec {
		sumSquares += float64(f) * float64(f)
	}
	if sumSquares == 0 {
		return
	}
	norm := float32(math.Sqrt(sumSquares))
	for i := range vec {
		vec[i] /= norm
	}
}
