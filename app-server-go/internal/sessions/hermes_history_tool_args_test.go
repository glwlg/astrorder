package sessions

import (
	"encoding/json"
	"testing"

	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
)

func TestProjectNativeHistoryPageBackfillsHermesToolCallArguments(t *testing.T) {
	assistantRaw, _ := json.Marshal(map[string]any{
		"id":      192568,
		"role":    "assistant",
		"content": "",
		"tool_calls": `[{"id":"call_vis_1","type":"function","function":{"name":"vision_analyze","arguments":"{\"image_url\":\"/home/luwei/.hermes/cache/scratch/qa_shots/aaa_v3_map2_waterfort.png\",\"question\":\"Inspect water reflections\"}"}}]`,
	})
	toolRaw, _ := json.Marshal(map[string]any{
		"id":           192569,
		"role":         "tool",
		"tool_call_id": "call_vis_1",
		"tool_name":    "vision_analyze",
		"content":      "Image attached natively for the main model (1039.9 KB). Answer using built-in vision.",
	})

	items, err := projectNativeHistoryPage(
		[]*pb.NativeJson{
			{Schema: "hermes.message.v1", Utf8Json: assistantRaw},
			{Schema: "hermes.message.v1", Utf8Json: toolRaw},
		},
		"ssh-hermes-wsl",
		"sid-1",
		"sid-1",
		"ssh-hermes-wsl",
		"hermes",
		true,
	)
	if err != nil {
		t.Fatalf("projectNativeHistoryPage failed: %v", err)
	}
	var toolRow map[string]any
	for _, it := range items {
		if it["role"] == "tool" {
			toolRow = it
		}
	}
	if toolRow == nil {
		t.Fatalf("missing tool row in %+v", items)
	}
	toolMap, _ := toolRow["tool"].(map[string]any)
	args, _ := toolMap["arguments"].(map[string]any)
	if toolMap["name"] != "vision_analyze" {
		t.Fatalf("tool name=%v, want vision_analyze", toolMap["name"])
	}
	if args["image_url"] != "/home/luwei/.hermes/cache/scratch/qa_shots/aaa_v3_map2_waterfort.png" {
		t.Fatalf("backfilled image_url=%v", args["image_url"])
	}
	if args["question"] != "Inspect water reflections" {
		t.Fatalf("backfilled question=%v", args["question"])
	}
}
