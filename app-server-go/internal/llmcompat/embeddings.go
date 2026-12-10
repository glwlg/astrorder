package llmcompat

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
)

const (
	// DefaultEmbeddingBatchSize caps how many inputs are sent per upstream embedding HTTP call.
	DefaultEmbeddingBatchSize = 16
	maxEmbeddingResponseBytes = 16 << 20
)

// EmbeddingRequest describes a text embedding call across OpenAI-compatible and Gemini protocols.
type EmbeddingRequest struct {
	Protocol string
	BaseURL  string
	APIKey   string
	Model    string
	Inputs   []string
}

// EmbeddingResponse contains L2-normalized float32 vectors in exact input order.
type EmbeddingResponse struct {
	Model   string
	Dims    int
	Vectors [][]float32
}

// EmbeddingsURL resolves the POST /embeddings endpoint from an OpenAI-compatible base URL.
// It preserves custom path prefixes (with or without /v1), strips an accidental
// /chat/completions suffix, and appends /embeddings unless already present.
func EmbeddingsURL(baseURL string) string {
	normalized := NormalizeBaseURL(baseURL)
	lower := strings.ToLower(normalized)
	if strings.HasSuffix(lower, "/chat/completions") {
		normalized = strings.TrimRight(normalized[:len(normalized)-len("/chat/completions")], "/")
		lower = strings.ToLower(normalized)
	}
	if strings.HasSuffix(lower, "/embeddings") {
		return normalized
	}
	return normalized + "/embeddings"
}

// CreateEmbeddings computes L2-normalized embedding vectors for req.Inputs.
// Inputs are automatically chunked into batches of up to DefaultEmbeddingBatchSize (16).
func CreateEmbeddings(ctx context.Context, client *http.Client, req EmbeddingRequest) (EmbeddingResponse, error) {
	if client == nil {
		client = http.DefaultClient
	}
	proto := NormalizeProtocol(req.Protocol)
	if proto == ProtocolAgent {
		return EmbeddingResponse{}, errors.New("Agent 直连协议不支持 Embedding 向量接口")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(req.BaseURL), "/")
	if baseURL == "" {
		return EmbeddingResponse{}, errors.New("embedding base URL is required")
	}
	model := strings.TrimSpace(req.Model)
	if model == "" {
		return EmbeddingResponse{}, errors.New("embedding model is required")
	}
	if len(req.Inputs) == 0 {
		return EmbeddingResponse{
			Model:   model,
			Dims:    0,
			Vectors: [][]float32{},
		}, nil
	}

	apiKey := strings.TrimSpace(req.APIKey)
	if proto == ProtocolGemini {
		return createGeminiEmbeddings(ctx, client, baseURL, apiKey, model, req.Inputs)
	}
	return createOpenAIEmbeddings(ctx, client, baseURL, apiKey, model, req.Inputs)
}

func createOpenAIEmbeddings(ctx context.Context, client *http.Client, baseURL, apiKey, model string, inputs []string) (EmbeddingResponse, error) {
	primary := EmbeddingsURL(baseURL)
	candidates := []string{primary}
	if parsed, err := url.Parse(baseURL); err == nil && parsed.Host != "" {
		if strings.TrimRight(parsed.Path, "/") == "" {
			fallback := baseURL + "/v1/embeddings"
			if fallback != primary {
				candidates = append(candidates, fallback)
			}
		}
	}

	resolvedEndpoint := ""
	respModel := model
	expectedDims := 0
	allVectors := make([][]float32, 0, len(inputs))

	for start := 0; start < len(inputs); start += DefaultEmbeddingBatchSize {
		end := start + DefaultEmbeddingBatchSize
		if end > len(inputs) {
			end = len(inputs)
		}
		batch := inputs[start:end]

		endpoints := candidates
		if resolvedEndpoint != "" {
			endpoints = []string{resolvedEndpoint}
		}

		batchModel, batchVecs, usedEndpoint, err := postOpenAIEmbeddingBatch(ctx, client, endpoints, apiKey, model, batch)
		if err != nil {
			return EmbeddingResponse{}, err
		}
		if resolvedEndpoint == "" {
			resolvedEndpoint = usedEndpoint
		}
		if batchModel != "" {
			respModel = batchModel
		}
		dims, err := validateAndNormalizeBatch(batchVecs, expectedDims)
		if err != nil {
			return EmbeddingResponse{}, err
		}
		expectedDims = dims
		allVectors = append(allVectors, batchVecs...)
	}

	return EmbeddingResponse{
		Model:   respModel,
		Dims:    expectedDims,
		Vectors: allVectors,
	}, nil
}

func postOpenAIEmbeddingBatch(ctx context.Context, client *http.Client, endpoints []string, apiKey, model string, batch []string) (string, [][]float32, string, error) {
	encoded, err := json.Marshal(map[string]any{
		"model": model,
		"input": batch,
	})
	if err != nil {
		return "", nil, "", fmt.Errorf("encode embedding request: %w", err)
	}

	var lastStatus int
	var lastRaw []byte
	var lastErr error
	for idx, endpoint := range endpoints {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(encoded))
		if err != nil {
			lastErr = err
			continue
		}
		httpReq.Header.Set("Content-Type", "application/json")
		if apiKey != "" {
			httpReq.Header.Set("Authorization", "Bearer "+apiKey)
		}
		resp, err := client.Do(httpReq)
		if err != nil {
			return "", nil, "", err
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxEmbeddingResponseBytes))
		resp.Body.Close()
		if readErr != nil {
			return "", nil, "", readErr
		}
		lastStatus = resp.StatusCode
		lastRaw = raw

		if resp.StatusCode == http.StatusNotFound && idx+1 < len(endpoints) {
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", nil, "", formatHTTPError(resp.StatusCode, raw)
		}

		respModel, vecs, parseErr := parseOpenAIEmbeddingResponse(raw, len(batch))
		if parseErr != nil {
			return "", nil, "", parseErr
		}
		return respModel, vecs, endpoint, nil
	}
	if lastStatus >= 400 {
		return "", nil, "", formatHTTPError(lastStatus, lastRaw)
	}
	if lastErr != nil {
		return "", nil, "", lastErr
	}
	return "", nil, "", errors.New("embedding request failed")
}

func parseOpenAIEmbeddingResponse(raw []byte, expectedCount int) (string, [][]float32, error) {
	var payload struct {
		Model string `json:"model"`
		Data  []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "", nil, fmt.Errorf("decode embedding response: %w", err)
	}
	if len(payload.Data) != expectedCount {
		return "", nil, fmt.Errorf("embedding response count mismatch: got %d, want %d", len(payload.Data), expectedCount)
	}

	allZeroIndex := expectedCount > 1
	for _, item := range payload.Data {
		if item.Index != 0 {
			allZeroIndex = false
			break
		}
	}

	ordered := make([][]float32, expectedCount)
	if allZeroIndex {
		for i, item := range payload.Data {
			ordered[i] = item.Embedding
		}
	} else {
		seen := make([]bool, expectedCount)
		for _, item := range payload.Data {
			if item.Index < 0 || item.Index >= expectedCount {
				return "", nil, fmt.Errorf("embedding response index out of range: %d", item.Index)
			}
			if seen[item.Index] {
				return "", nil, fmt.Errorf("duplicate embedding response index: %d", item.Index)
			}
			seen[item.Index] = true
			ordered[item.Index] = item.Embedding
		}
	}
	return strings.TrimSpace(payload.Model), ordered, nil
}

func createGeminiEmbeddings(ctx context.Context, client *http.Client, baseURL, apiKey, model string, inputs []string) (EmbeddingResponse, error) {
	cleanModel := strings.TrimPrefix(strings.TrimSpace(model), "models/")
	if cleanModel == "" {
		return EmbeddingResponse{}, errors.New("embedding model is required")
	}
	modelResource := "models/" + cleanModel
	normBase := NormalizeGeminiBaseURL(baseURL)

	expectedDims := 0
	allVectors := make([][]float32, 0, len(inputs))

	for start := 0; start < len(inputs); start += DefaultEmbeddingBatchSize {
		end := start + DefaultEmbeddingBatchSize
		if end > len(inputs) {
			end = len(inputs)
		}
		batch := inputs[start:end]

		var endpoint string
		var body any
		if len(batch) == 1 {
			endpoint = normBase + "/models/" + url.PathEscape(cleanModel) + ":embedContent"
			body = map[string]any{
				"model": modelResource,
				"content": map[string]any{
					"parts": []map[string]string{{"text": batch[0]}},
				},
			}
		} else {
			endpoint = normBase + "/models/" + url.PathEscape(cleanModel) + ":batchEmbedContents"
			requests := make([]map[string]any, 0, len(batch))
			for _, text := range batch {
				requests = append(requests, map[string]any{
					"model": modelResource,
					"content": map[string]any{
						"parts": []map[string]string{{"text": text}},
					},
				})
			}
			body = map[string]any{"requests": requests}
		}

		encoded, err := json.Marshal(body)
		if err != nil {
			return EmbeddingResponse{}, fmt.Errorf("encode gemini embedding request: %w", err)
		}
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(encoded))
		if err != nil {
			return EmbeddingResponse{}, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		if apiKey != "" {
			httpReq.Header.Set("x-goog-api-key", apiKey)
		}
		resp, err := client.Do(httpReq)
		if err != nil {
			return EmbeddingResponse{}, err
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxEmbeddingResponseBytes))
		resp.Body.Close()
		if readErr != nil {
			return EmbeddingResponse{}, readErr
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return EmbeddingResponse{}, formatHTTPError(resp.StatusCode, raw)
		}

		var batchVecs [][]float32
		if len(batch) == 1 {
			var single struct {
				Embedding struct {
					Values []float32 `json:"values"`
				} `json:"embedding"`
			}
			if err := json.Unmarshal(raw, &single); err != nil {
				return EmbeddingResponse{}, fmt.Errorf("decode gemini embedding response: %w", err)
			}
			batchVecs = [][]float32{single.Embedding.Values}
		} else {
			var multi struct {
				Embeddings []struct {
					Values []float32 `json:"values"`
				} `json:"embeddings"`
			}
			if err := json.Unmarshal(raw, &multi); err != nil {
				return EmbeddingResponse{}, fmt.Errorf("decode gemini batch embedding response: %w", err)
			}
			if len(multi.Embeddings) != len(batch) {
				return EmbeddingResponse{}, fmt.Errorf("gemini embedding response count mismatch: got %d, want %d", len(multi.Embeddings), len(batch))
			}
			batchVecs = make([][]float32, len(multi.Embeddings))
			for i, item := range multi.Embeddings {
				batchVecs[i] = item.Values
			}
		}

		dims, err := validateAndNormalizeBatch(batchVecs, expectedDims)
		if err != nil {
			return EmbeddingResponse{}, err
		}
		expectedDims = dims
		allVectors = append(allVectors, batchVecs...)
	}

	return EmbeddingResponse{
		Model:   cleanModel,
		Dims:    expectedDims,
		Vectors: allVectors,
	}, nil
}

func validateAndNormalizeBatch(batch [][]float32, expectedDims int) (int, error) {
	dims := expectedDims
	for i, vec := range batch {
		if len(vec) == 0 {
			return 0, fmt.Errorf("embedding vector at index %d is empty", i)
		}
		if dims == 0 {
			dims = len(vec)
		} else if len(vec) != dims {
			return 0, fmt.Errorf("inconsistent embedding dimensions: got %d, want %d", len(vec), dims)
		}
		for _, v := range vec {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				return 0, fmt.Errorf("embedding vector at index %d contains non-finite value", i)
			}
		}
		batch[i] = NormalizeL2(vec)
	}
	return dims, nil
}

func formatHTTPError(status int, raw []byte) error {
	if detail := ExtractErrorMessage(raw); detail != "" {
		return fmt.Errorf("HTTP %d: %s", status, detail)
	}
	return fmt.Errorf("HTTP %d", status)
}

// NormalizeL2 returns a unit-length L2-normalized copy of vec.
// Zero-norm vectors are copied unchanged.
func NormalizeL2(vec []float32) []float32 {
	if len(vec) == 0 {
		return nil
	}
	out := make([]float32, len(vec))
	var sum float64
	for _, v := range vec {
		fv := float64(v)
		sum += fv * fv
	}
	norm := math.Sqrt(sum)
	if norm == 0 || math.IsNaN(norm) || math.IsInf(norm, 0) {
		copy(out, vec)
		return out
	}
	inv := 1.0 / norm
	for i, v := range vec {
		out[i] = float32(float64(v) * inv)
	}
	return out
}

// EncodeVectorFloat32 serializes a float32 vector into little-endian raw bytes suitable for SQLite BLOB storage.
func EncodeVectorFloat32(vec []float32) []byte {
	if len(vec) == 0 {
		return nil
	}
	buf := make([]byte, len(vec)*4)
	for i, v := range vec {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(v))
	}
	return buf
}

// DecodeVectorFloat32 deserializes little-endian float32 BLOB bytes back into a slice.
// Returns nil if raw is empty or not a multiple of 4 bytes.
func DecodeVectorFloat32(raw []byte) []float32 {
	if len(raw) == 0 || len(raw)%4 != 0 {
		return nil
	}
	n := len(raw) / 4
	out := make([]float32, n)
	for i := 0; i < n; i++ {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[i*4:]))
	}
	return out
}

// DotProduct computes the inner product of two equal-length vectors.
// For L2-normalized vectors, this equals exact cosine similarity.
func DotProduct(a, b []float32) float32 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var sum float64
	for i := range a {
		sum += float64(a[i]) * float64(b[i])
	}
	return float32(sum)
}
