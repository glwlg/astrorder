package llmcompat

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestEmbeddingsURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"http://192.168.1.100:3425/v1", "http://192.168.1.100:3425/v1/embeddings"},
		{"http://192.168.1.100:3425/v1/", "http://192.168.1.100:3425/v1/embeddings"},
		{"http://192.168.1.100:3425/magpie/api/", "http://192.168.1.100:3425/magpie/api/embeddings"},
		{"https://api.openai.com/v1/chat/completions", "https://api.openai.com/v1/embeddings"},
		{"https://api.openai.com/v1/embeddings/", "https://api.openai.com/v1/embeddings"},
		{"https://generativelanguage.googleapis.com/v1beta", "https://generativelanguage.googleapis.com/v1beta/openai/embeddings"},
		{"https://api.example.com", "https://api.example.com/embeddings"},
	}
	for _, tc := range cases {
		if got := EmbeddingsURL(tc.in); got != tc.want {
			t.Fatalf("EmbeddingsURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCreateEmbeddingsOpenAIBatchingOrderingAndL2Normalization(t *testing.T) {
	var calls atomic.Int32
	var gotAuth string
	var gotBatchSizes []int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		gotAuth = r.Header.Get("Authorization")
		if r.URL.Path != "/magpie/v1/embeddings" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var req struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if req.Model != "group/eb" {
			t.Errorf("unexpected model: %q", req.Model)
		}
		gotBatchSizes = append(gotBatchSizes, len(req.Input))

		// Return items intentionally reversed by index to verify sorting.
		type item struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		data := make([]item, 0, len(req.Input))
		for i := len(req.Input) - 1; i >= 0; i-- {
			// Encode input ordinal deterministically: [3, 4, ordinal]
			var ord float32
			_, _ = fmt.Sscanf(req.Input[i], "item-%f", &ord)
			data = append(data, item{
				Index:     i,
				Embedding: []float32{3, 4, ord},
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "group/eb",
			"data":  data,
		})
	}))
	defer srv.Close()

	// 20 inputs -> should split into 2 batches: 16 + 4.
	inputs := make([]string, 20)
	for i := range inputs {
		inputs[i] = fmt.Sprintf("item-%d", i)
	}

	resp, err := CreateEmbeddings(context.Background(), srv.Client(), EmbeddingRequest{
		Protocol: ProtocolOpenAI,
		BaseURL:  srv.URL + "/magpie/v1",
		APIKey:   "sk-magpie-123",
		Model:    "group/eb",
		Inputs:   inputs,
	})
	if err != nil {
		t.Fatalf("CreateEmbeddings failed: %v", err)
	}
	if calls.Load() != 2 || len(gotBatchSizes) != 2 || gotBatchSizes[0] != 16 || gotBatchSizes[1] != 4 {
		t.Fatalf("expected 2 batches [16, 4], got calls=%d sizes=%v", calls.Load(), gotBatchSizes)
	}
	if gotAuth != "Bearer sk-magpie-123" {
		t.Fatalf("unexpected auth header: %q", gotAuth)
	}
	if resp.Model != "group/eb" || resp.Dims != 3 || len(resp.Vectors) != 20 {
		t.Fatalf("unexpected response metadata: model=%q dims=%d len=%d", resp.Model, resp.Dims, len(resp.Vectors))
	}

	// Verify item 0 ([3, 4, 0] -> [0.6, 0.8, 0.0]) and unit norm on every vector.
	if math.Abs(float64(resp.Vectors[0][0]-0.6)) > 1e-5 || math.Abs(float64(resp.Vectors[0][1]-0.8)) > 1e-5 || math.Abs(float64(resp.Vectors[0][2])) > 1e-5 {
		t.Fatalf("vector[0] mismatch: %v", resp.Vectors[0])
	}
	for i, vec := range resp.Vectors {
		norm := math.Sqrt(float64(DotProduct(vec, vec)))
		if math.Abs(norm-1.0) > 1e-5 {
			t.Fatalf("vector[%d] not unit-normalized: norm=%v vec=%v", i, norm, vec)
		}
		// Verify monotonic ordering on 3rd component ratio (ord / norm)
		if i > 0 && vec[2] <= resp.Vectors[i-1][2] {
			t.Fatalf("vectors out of order at %d: prev=%v cur=%v", i, resp.Vectors[i-1], vec)
		}
	}
}

func TestCreateEmbeddingsOpenAIBareHostV1FallbackAndErrorHandling(t *testing.T) {
	t.Run("bare host falls back to /v1/embeddings on 404", func(t *testing.T) {
		var paths []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			paths = append(paths, r.URL.Path)
			if r.URL.Path == "/embeddings" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"model":"text-embedding-3-small","data":[{"index":0,"embedding":[1,0,0]}]}`))
		}))
		defer srv.Close()

		resp, err := CreateEmbeddings(context.Background(), srv.Client(), EmbeddingRequest{
			Protocol: ProtocolOpenAI,
			BaseURL:  srv.URL,
			APIKey:   "sk-test",
			Model:    "text-embedding-3-small",
			Inputs:   []string{"hello"},
		})
		if err != nil {
			t.Fatalf("CreateEmbeddings fallback failed: %v", err)
		}
		if resp.Dims != 3 || len(paths) != 2 || paths[0] != "/embeddings" || paths[1] != "/v1/embeddings" {
			t.Fatalf("unexpected fallback behavior: dims=%d paths=%v", resp.Dims, paths)
		}
	})

	t.Run("sanitizes upstream HTTP error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"Invalid API key provided"}}`))
		}))
		defer srv.Close()

		_, err := CreateEmbeddings(context.Background(), srv.Client(), EmbeddingRequest{
			Protocol: ProtocolOpenAI,
			BaseURL:  srv.URL + "/v1",
			APIKey:   "sk-bad",
			Model:    "group/eb",
			Inputs:   []string{"hello"},
		})
		if err == nil || !strings.Contains(err.Error(), "HTTP 401") || !strings.Contains(err.Error(), "Invalid API key provided") {
			t.Fatalf("expected sanitized 401 error, got %v", err)
		}
	})

	t.Run("rejects inconsistent dimensions", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"model":"m","data":[{"index":0,"embedding":[1,2]},{"index":1,"embedding":[1,2,3]}]}`))
		}))
		defer srv.Close()

		_, err := CreateEmbeddings(context.Background(), srv.Client(), EmbeddingRequest{
			Protocol: ProtocolOpenAI,
			BaseURL:  srv.URL + "/v1",
			APIKey:   "sk-test",
			Model:    "m",
			Inputs:   []string{"a", "b"},
		})
		if err == nil || !strings.Contains(err.Error(), "inconsistent embedding dimensions") {
			t.Fatalf("expected inconsistent dimensions error, got %v", err)
		}
	})

	t.Run("rejects agent protocol", func(t *testing.T) {
		_, err := CreateEmbeddings(context.Background(), nil, EmbeddingRequest{
			Protocol: ProtocolAgent,
			Model:    "gpt-5.4",
			Inputs:   []string{"hello"},
		})
		if err == nil {
			t.Fatal("expected error for agent protocol")
		}
	})
}

func TestCreateEmbeddingsGeminiSingleAndBatch(t *testing.T) {
	var paths []string
	var gotKey string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		gotKey = r.Header.Get("x-goog-api-key")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, ":embedContent"):
			_, _ = w.Write([]byte(`{"embedding":{"values":[0, 3, 4]}}`))
		case strings.HasSuffix(r.URL.Path, ":batchEmbedContents"):
			_, _ = w.Write([]byte(`{"embeddings":[{"values":[3, 4, 0]},{"values":[0, 0, 5]}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// Single input -> :embedContent
	single, err := CreateEmbeddings(context.Background(), srv.Client(), EmbeddingRequest{
		Protocol: ProtocolGemini,
		BaseURL:  srv.URL + "/v1beta",
		APIKey:   "AIza-gem-key",
		Model:    "text-embedding-004",
		Inputs:   []string{"single"},
	})
	if err != nil {
		t.Fatalf("gemini single embed failed: %v", err)
	}
	if single.Dims != 3 || len(single.Vectors) != 1 || math.Abs(float64(single.Vectors[0][1]-0.6)) > 1e-5 {
		t.Fatalf("unexpected gemini single result: %+v", single)
	}

	// Multiple inputs -> :batchEmbedContents
	batch, err := CreateEmbeddings(context.Background(), srv.Client(), EmbeddingRequest{
		Protocol: ProtocolGemini,
		BaseURL:  srv.URL + "/v1beta",
		APIKey:   "AIza-gem-key",
		Model:    "models/text-embedding-004",
		Inputs:   []string{"first", "second"},
	})
	if err != nil {
		t.Fatalf("gemini batch embed failed: %v", err)
	}
	if batch.Model != "text-embedding-004" || batch.Dims != 3 || len(batch.Vectors) != 2 {
		t.Fatalf("unexpected gemini batch result: %+v", batch)
	}
	if math.Abs(float64(batch.Vectors[1][2]-1.0)) > 1e-5 {
		t.Fatalf("expected normalized [0,0,1], got %v", batch.Vectors[1])
	}
	if gotKey != "AIza-gem-key" || len(paths) != 2 ||
		paths[0] != "/v1beta/models/text-embedding-004:embedContent" ||
		paths[1] != "/v1beta/models/text-embedding-004:batchEmbedContents" {
		t.Fatalf("unexpected gemini paths=%v key=%q", paths, gotKey)
	}
}

func TestVectorEncodeDecodeAndDotProduct(t *testing.T) {
	orig := NormalizeL2([]float32{1.5, -2.25, 3.75, 0.5})
	raw := EncodeVectorFloat32(orig)
	if len(raw) != len(orig)*4 {
		t.Fatalf("unexpected encoded byte length: %d", len(raw))
	}
	decoded := DecodeVectorFloat32(raw)
	if len(decoded) != len(orig) {
		t.Fatalf("decoded length mismatch: got %d want %d", len(decoded), len(orig))
	}
	for i := range orig {
		if decoded[i] != orig[i] {
			t.Fatalf("roundtrip mismatch at %d: got %v want %v", i, decoded[i], orig[i])
		}
	}
	if dot := DotProduct(orig, decoded); math.Abs(float64(dot-1.0)) > 1e-5 {
		t.Fatalf("expected self dot product ~1.0, got %v", dot)
	}
	if DecodeVectorFloat32([]byte{1, 2, 3}) != nil {
		t.Fatal("expected nil for misaligned byte slice")
	}
}
