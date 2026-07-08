package embedding

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// openAIModel is the embedding model. text-embedding-3-small returns 1536 dims.
const openAIModel = "text-embedding-3-small"

// openAIEndpoint is the embeddings API URL.
const openAIEndpoint = "https://api.openai.com/v1/embeddings"

// OpenAI calls the OpenAI embeddings API. It uses only the standard library.
type OpenAI struct {
	apiKey string
	http   *http.Client
}

// NewOpenAI returns an OpenAI embedder using the given API key.
func NewOpenAI(apiKey string) *OpenAI {
	return &OpenAI{
		apiKey: apiKey,
		http:   &http.Client{Timeout: 30 * time.Second},
	}
}

// Dim reports the embedding dimensionality.
func (o *OpenAI) Dim() int { return Dimensions }

// Embed returns the OpenAI embedding for text.
func (o *OpenAI) Embed(ctx context.Context, text string) ([]float32, error) {
	reqBody, err := json.Marshal(map[string]any{
		"model": openAIModel,
		"input": text,
	})
	if err != nil {
		return nil, fmt.Errorf("marshal embedding request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, openAIEndpoint, bytes.NewReader(reqBody))
	if err != nil {
		return nil, fmt.Errorf("build embedding request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+o.apiKey)

	resp, err := o.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("call embeddings api: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return nil, fmt.Errorf("embeddings api status %d: %s", resp.StatusCode, body)
	}

	var parsed struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("decode embeddings response: %w", err)
	}
	if len(parsed.Data) == 0 {
		return nil, fmt.Errorf("embeddings api returned no data")
	}
	return parsed.Data[0].Embedding, nil
}
