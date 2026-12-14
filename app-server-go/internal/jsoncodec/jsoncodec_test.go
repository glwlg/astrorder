package jsoncodec

import (
	"bytes"
	jsonv1 "encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestUnmarshalUseNumberPreservesLargeInt64(t *testing.T) {
	raw := []byte(`{"row_id":9007199254740993,"role":"assistant","ok":true,"empty":null,"tags":["a","b"],"nested":{"count":42,"ratio":3.14}}`)
	var m map[string]any
	if err := UnmarshalUseNumber(raw, &m); err != nil {
		t.Fatalf("UnmarshalUseNumber failed: %v", err)
	}
	num, ok := m["row_id"].(jsonv1.Number)
	if !ok || num.String() != "9007199254740993" {
		t.Fatalf("row_id = %#v (%T), want json.Number(9007199254740993)", m["row_id"], m["row_id"])
	}
	if m["role"] != "assistant" || m["ok"] != true || m["empty"] != nil {
		t.Fatalf("unexpected decoded scalars: %#v", m)
	}
	nested, ok := m["nested"].(map[string]any)
	if !ok {
		t.Fatalf("nested = %#v", m["nested"])
	}
	if n, ok := nested["count"].(jsonv1.Number); !ok || n.String() != "42" {
		t.Fatalf("nested.count = %#v", nested["count"])
	}
}

func TestMarshalPreservesNilSliceAndMapAsNull(t *testing.T) {
	type sample struct {
		Items []string       `json:"items"`
		Meta  map[string]any `json:"meta"`
		HTML  string         `json:"html"`
	}
	raw, err := Marshal(sample{HTML: "<div>a & b</div>"})
	if err != nil {
		t.Fatal(err)
	}
	got := string(raw)
	if !strings.Contains(got, `"items":null`) || !strings.Contains(got, `"meta":null`) {
		t.Fatalf("expected nil slice/map as null, got %s", got)
	}
	if !strings.Contains(got, `"html":"<div>a & b</div>"`) {
		t.Fatalf("expected unescaped HTML in JSON API payload, got %s", got)
	}
}

func TestMarshalDeterministicProducesIdenticalBytes(t *testing.T) {
	m := map[string]any{"z": 1, "a": 2, "m": map[string]any{"k2": "v2", "k1": "v1"}}
	first, err := MarshalDeterministic(m)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		next, err := MarshalDeterministic(m)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(first, next) {
			t.Fatalf("non-deterministic output: %s vs %s", first, next)
		}
	}
}

func buildBenchHistoryPayload() (map[string]any, []byte) {
	items := make([]map[string]any, 60)
	for i := range items {
		items[i] = map[string]any{
			"id":         fmt.Sprintf("msg-%04d", i),
			"role":       "assistant",
			"kind":       "message",
			"row_id":     jsonv1.Number(fmt.Sprintf("%d", 9007199254740000+i)),
			"text":       strings.Repeat("Here is a <code>HTML &amp; JSON</code> snippet with markdown -> output.\n", 8),
			"created_at": "2026-12-14T00:00:00.000Z",
			"meta": map[string]any{
				"model":  "gemini-4-neon",
				"tokens": 1234 + i,
				"cached": i%2 == 0,
			},
		}
	}
	payload := map[string]any{"items": items, "next_cursor": "native:cursor-abc-123"}
	raw, _ := jsonv1.Marshal(payload)
	return payload, raw
}

func BenchmarkMarshalHistory_V1(b *testing.B) {
	payload, _ := buildBenchHistoryPayload()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := jsonv1.Marshal(payload); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMarshalHistory_FastJSON(b *testing.B) {
	payload, _ := buildBenchHistoryPayload()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Marshal(payload); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMarshalHistory_FastJSONDeterministic(b *testing.B) {
	payload, _ := buildBenchHistoryPayload()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := MarshalDeterministic(payload); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkUnmarshalUseNumber_V1(b *testing.B) {
	_, raw := buildBenchHistoryPayload()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var out map[string]any
		dec := jsonv1.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&out); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkUnmarshalUseNumber_FastJSON(b *testing.B) {
	_, raw := buildBenchHistoryPayload()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var out map[string]any
		if err := UnmarshalUseNumber(raw, &out); err != nil {
			b.Fatal(err)
		}
	}
}
