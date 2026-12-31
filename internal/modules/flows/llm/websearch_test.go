package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOpenAIWebSearch(t *testing.T) {
	output := `"output":[{"type":"reasoning","id":"r1","encrypted_content":"enc"},{"type":"web_search_call","id":"w1","status":"completed","action":{"type":"search","query":"q"}},
{"type":"message","id":"m1","role":"assistant","content":[{"type":"output_text","text":"Five.","annotations":[{"type":"url_citation","url":"https://a.example/x","title":"X"},{"type":"url_citation","url":"https://a.example/x","title":"X"}]}]},
{"type":"function_call","id":"f1","call_id":"c1","name":"add","arguments":"{\"a\":2,\"b\":3}"}],"usage":{"input_tokens":100,"output_tokens":20,"input_tokens_details":{"cached_tokens":40}}`
	m := newMock(t, func(w http.ResponseWriter, body map[string]any) {
		if body["stream"] == true {
			sse(w, `data: {"type":"response.output_text.delta","delta":"Five."}`, `data: {"type":"response.completed","response":{"model":"gpt-x","status":"completed",`+strings.ReplaceAll(output, "\n", "")+`}}`)
			return
		}
		fmt.Fprint(w, `{"model":"gpt-x","status":"completed",`+output+`}`)
	})
	model, _ := New(provider(t, "ai_openai"), m.srv.URL, "gpt-x", egress("Authorization", "Bearer k"))
	ask := Request{System: "Be brief.", Messages: []Message{Text("user", "2+3?")}, Tools: []Tool{addTool}, MaxTokens: 50,
		WebSearch: &WebSearch{MaxUses: 4, Allowed: []string{"a.example"}}, JSONSchema: map[string]any{"type": "object"}}
	for _, stream := range []bool{false, true} {
		var said strings.Builder
		ask.Stream, ask.OnText = stream, func(s string) { said.WriteString(s) }
		res, err := model.Chat(context.Background(), ask)
		if err != nil {
			t.Fatal(err)
		}
		if res.Message.TextOf() != "Five." || res.StopReason != StopToolUse || res.Usage != (Usage{Input: 60, Output: 20, CacheRead: 40, WebSearches: 1}) ||
			len(res.Sources) != 1 || res.Sources[0].URL != "https://a.example/x" || len(res.Message.ToolCalls()) != 1 {
			t.Fatalf("stream %v: %+v", stream, res)
		}
		if stream && said.String() != "Five." {
			t.Fatalf("streamed %q", said.String())
		}
		// The next turn sends the reply back in its order, reasoning
		// included, and then the tool's result.
		next := ask
		next.Messages = append(next.Messages, res.Message, Message{Role: "user", Content: []Part{{Type: PartToolResult, ToolUseID: "c1", Text: "5"}}})
		if _, err := model.Chat(context.Background(), next); err != nil {
			t.Fatal(err)
		}
		var order []string
		for _, it := range m.bodies[len(m.bodies)-1]["input"].([]any) {
			order = append(order, fmt.Sprint(it.(map[string]any)["type"]))
		}
		if strings.Join(order, " ") != "message reasoning web_search_call message function_call function_call_output" {
			t.Fatalf("order = %v", order)
		}
	}
	first := m.bodies[0]
	b, _ := json.Marshal(first["tools"])
	if m.paths[0] != "/responses" || first["store"] != false || first["instructions"] != "Be brief." || first["max_tool_calls"] != 4.0 || !strings.Contains(string(b), `"allowed_domains":["a.example"]`) {
		t.Fatalf("request %s %v", m.paths[0], first)
	}
	ask.WebSearch = &WebSearch{Blocked: []string{"b.example"}}
	if _, err := model.Chat(context.Background(), ask); err == nil || !strings.Contains(err.Error(), "cannot leave domains out") {
		t.Fatalf("blocked domains: %v", err)
	}
	// Memory keeps none of the provider's own blocks.
	if b, _ := json.Marshal(WithoutOpaque([]Message{{Role: "assistant", Content: []Part{{Type: PartOpaque}, {Type: PartText, Text: "a", Provider: "anthropic", Raw: json.RawMessage(`{"x":1}`)}}}})); string(b) != `[{"role":"assistant","content":[{"type":"text","text":"a"}]}]` {
		t.Fatalf("memory = %s", b)
	}
}

func TestOpenAIWebSearchFails(t *testing.T) {
	m := newMock(t, func(w http.ResponseWriter, body map[string]any) {
		sse(w, `data: {"type":"response.failed","response":{"status":"failed","error":{"message":"overloaded"}}}`)
	})
	model, _ := New(provider(t, "ai_xai"), m.srv.URL, "grok-x", egress("Authorization", "Bearer k"))
	_, err := model.Chat(context.Background(), Request{Messages: []Message{Text("user", "x")}, Stream: true, WebSearch: &WebSearch{Blocked: []string{"b.example"}}})
	if err == nil || !Retryable(err) || !strings.Contains(err.Error(), "overloaded") {
		t.Fatalf("err = %v", err)
	}
	if b, _ := json.Marshal(m.bodies[0]["tools"]); !strings.Contains(string(b), `"excluded_domains":["b.example"]`) {
		t.Fatalf("tools = %s", b)
	}
}

func TestGeminiWebSearch(t *testing.T) {
	m := newMock(t, func(w http.ResponseWriter, body map[string]any) {
		fmt.Fprint(w, `{"modelVersion":"gemini-x","candidates":[{"finishReason":"STOP","content":{"role":"model","parts":[
{"thoughtSignature":"s1","toolCall":{"toolType":"GOOGLE_SEARCH_WEB","args":{"queries":["q"]},"id":"g1"}},
{"thoughtSignature":"s2","toolResponse":{"toolType":"GOOGLE_SEARCH_WEB","response":{},"id":"g1"}},
{"functionCall":{"name":"add","args":{"a":2,"b":3}}},{"thoughtSignature":"s3","functionCall":{"name":"add","args":{"a":4,"b":5},"id":"f9"}}]},
"groundingMetadata":{"webSearchQueries":["q","r"],"groundingChunks":[{"web":{"uri":"https://a.example","title":"A"}}]}}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":5}}`)
	})
	model, _ := New(provider(t, "ai_gemini"), m.srv.URL, "gemini-x", egress("X-Goog-Api-Key", "k"))
	ask := Request{Messages: []Message{Text("user", "x")}, Tools: []Tool{addTool}, WebSearch: &WebSearch{MaxUses: 5}}
	res, err := model.Chat(context.Background(), ask)
	if err != nil {
		t.Fatal(err)
	}
	calls := res.Message.ToolCalls()
	if len(calls) != 2 || calls[0].ID == calls[1].ID || calls[1].ID != "f9" || res.Usage.WebSearches != 2 || res.Usage.Input != 10 || len(res.Sources) != 1 {
		t.Fatalf("%+v", res)
	}
	again, _ := model.Chat(context.Background(), ask)
	if again.Message.ToolCalls()[0].ID == calls[0].ID {
		t.Fatal("two calls share an ID")
	}
	ask.Messages = append(ask.Messages, res.Message, Message{Role: "user", Content: []Part{{Type: PartToolResult, ToolUseID: calls[0].ID, Text: "5"}, {Type: PartToolResult, ToolUseID: "f9", Text: "9"}}})
	if _, err := model.Chat(context.Background(), ask); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(m.bodies[2])
	for _, want := range []string{`"includeServerSideToolInvocations":true`, `"googleSearch":{}`, `"thoughtSignature":"s1"`, `"toolResponse":{`, `"id":"f9"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no %s in %s", want, b)
		}
	}
	if strings.Contains(string(b), geminiCallID) {
		t.Error("an ID of ours went to Gemini")
	}
	ask.WebSearch.Allowed = []string{"a.example"}
	if _, err := model.Chat(context.Background(), ask); err == nil || !strings.Contains(err.Error(), "no list of domains") {
		t.Fatalf("err = %v", err)
	}
}

func TestAnthropicWebSearchStreams(t *testing.T) {
	m := newMock(t, func(w http.ResponseWriter, body map[string]any) {
		sse(w, "event: message_start\n"+`data: {"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"claude-x","content":[],"stop_reason":null,"usage":{"input_tokens":4,"output_tokens":1}}}`,
			"event: content_block_start\n"+`data: {"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"s1","name":"web_search","input":{}}}`,
			"event: content_block_delta\n"+`data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"query\":\"five\"}"}}`,
			"event: content_block_stop\n"+`data: {"type":"content_block_stop","index":0}`,
			"event: content_block_start\n"+`data: {"type":"content_block_start","index":1,"content_block":{"type":"web_search_tool_result","tool_use_id":"s1","content":[{"type":"web_search_result","url":"https://a.example","title":"A","encrypted_content":"enc"}]}}`,
			"event: content_block_stop\n"+`data: {"type":"content_block_stop","index":1}`,
			"event: content_block_start\n"+`data: {"type":"content_block_start","index":2,"content_block":{"type":"text","text":"","citations":[]}}`,
			"event: content_block_delta\n"+`data: {"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"Five."}}`,
			"event: content_block_delta\n"+`data: {"type":"content_block_delta","index":2,"delta":{"type":"citations_delta","citation":{"type":"web_search_result_location","url":"https://a.example","title":"A","encrypted_index":"idx","cited_text":"five"}}}`,
			"event: content_block_stop\n"+`data: {"type":"content_block_stop","index":2}`,
			"event: message_delta\n"+`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":4,"server_tool_use":{"web_search_requests":1}}}`,
			"event: message_stop\n"+`data: {"type":"message_stop"}`)
	})
	model, _ := New(provider(t, "ai_anthropic"), m.srv.URL, "claude-x", egress("X-Api-Key", "k"))
	ask := Request{Messages: []Message{Text("user", "x")}, Stream: true, WebSearch: &WebSearch{Blocked: []string{"b.example"}}}
	res, err := model.Chat(context.Background(), ask)
	if err != nil {
		t.Fatal(err)
	}
	if res.Message.TextOf() != "Five." || len(res.Sources) != 1 || res.Usage.WebSearches != 1 {
		t.Fatalf("%+v", res)
	}
	ask.Messages = append(ask.Messages, res.Message, Text("user", "y"))
	if _, err := model.Chat(context.Background(), ask); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(m.bodies[1]["messages"])
	for _, want := range []string{`"query":"five"`, `"encrypted_content":"enc"`, `"encrypted_index":"idx"`, `"text":"Five."`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no %s in %s", want, b)
		}
	}
}

func TestGenerateImages(t *testing.T) {
	const png = "iVBORw0KGgoAAAAN"
	m := newMock(t, func(w http.ResponseWriter, body map[string]any) {
		if body["contents"] != nil {
			fmt.Fprint(w, `{"candidates":[{"content":{"parts":[{"text":"Here."},{"inlineData":{"mimeType":"image/png","data":"`+png+`"}}]}}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":90}}`)
			return
		}
		if body["model"] == "links" {
			fmt.Fprint(w, `{"data":[{"url":"http://10.0.0.1/x.png"}]}`)
			return
		}
		fmt.Fprint(w, `{"data":[{"b64_json":"`+png+`"}],"usage":{"input_tokens":3,"output_tokens":90}}`)
	})
	make := func(name, model string, req ImageRequest) ([]Image, Usage, error) {
		return GenerateImages(context.Background(), provider(t, name), m.srv.URL, model, egress("X", "k"), req)
	}
	for name, req := range map[string]ImageRequest{
		"ai_openai": {Prompt: "a cat", Size: "1024x1024", Format: "png", Quality: "low"}, "ai_xai": {Prompt: "a cat", Aspect: "16:9", Resolution: "2K"},
		"ai_gemini": {Prompt: "a cat", Aspect: "16:9", Resolution: "2k"}, "ai_openai_compatible": {Prompt: "a cat"}} {
		got, usage, err := make(name, "m", req)
		if err != nil || len(got) != 1 || got[0].MIME != "image/png" || usage.Output != 90 {
			t.Errorf("%s: %v %v %v", name, got, usage, err)
		}
		b, _ := json.Marshal(m.bodies[len(m.bodies)-1])
		want := map[string]string{"ai_openai": `"output_format":"png"`, "ai_xai": `"resolution":"2k"`, "ai_gemini": `"imageSize":"2K"`, "ai_openai_compatible": `"response_format":"b64_json"`}[name]
		if !strings.Contains(string(b), want) {
			t.Errorf("%s: no %s in %s", name, want, b)
		}
	}
	// A setting the provider does not take is refused, never dropped.
	if _, _, err := make("ai_gemini", "m", ImageRequest{Prompt: "x", Size: "1x1"}); err == nil {
		t.Error("Gemini takes no size")
	}
	if _, _, err := make("ai_openai", "m", ImageRequest{Prompt: "x", Aspect: "1:1"}); err == nil {
		t.Error("OpenAI takes no aspect ratio")
	}
	if _, _, err := make("ai_anthropic", "m", ImageRequest{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), "makes no images") {
		t.Errorf("err = %v", err)
	}
	// An address in the answer is never fetched.
	if _, _, err := make("ai_openai_compatible", "links", ImageRequest{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), "address instead") {
		t.Errorf("err = %v", err)
	}
}

func TestGenerateSpeech(t *testing.T) {
	kind := "audio/L16;rate=24000"
	m := newMock(t, func(w http.ResponseWriter, body map[string]any) {
		if body["contents"] != nil {
			fmt.Fprint(w, `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"`+kind+`","data":"AAECAw=="}}]}}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":90}}`)
			return
		}
		fmt.Fprint(w, "ID3sound")
	})
	speak := func(name, voice string) (Image, Usage, error) {
		return GenerateSpeech(context.Background(), provider(t, name), m.srv.URL, "m", egress("X", "k"), SpeechRequest{Text: "Hello", Voice: voice, Style: "warm"})
	}
	x, usage, err := speak("ai_gemini", "Kore")
	if err != nil || x.MIME != "audio/wav" || len(x.Data) != 48 || string(x.Data[:4]) != "RIFF" || usage.Output != 90 {
		t.Fatalf("%v %v %v", x, usage, err)
	}
	b, _ := json.Marshal(m.bodies[0])
	if !strings.Contains(string(b), `"voice":"Kore"`) || !strings.Contains(string(b), `"style":"warm"`) {
		t.Fatalf("%s", b)
	}
	if x, _, err = speak("ai_openai_compatible", "a"); err != nil || x.MIME != "audio/mpeg" {
		t.Fatalf("%v %v", x, err)
	}
	if kind = "text/plain"; true {
		if _, _, err = speak("ai_gemini", "Kore"); err == nil {
			t.Error("bytes that are no sound were taken")
		}
	}
	for _, name := range []string{"ai_openai", "ai_anthropic"} {
		if _, _, err = speak(name, "a"); err == nil {
			t.Errorf("%s speaks", name)
		}
	}
	if _, _, err = speak("ai_gemini", ""); err == nil {
		t.Error("no voice")
	}
}

func TestPicturesThatStartFromOthers(t *testing.T) {
	const png = "iVBORw0KGgoAAAAN"
	kinds := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kinds = append(kinds, r.URL.Path+" "+strings.Split(r.Header.Get("Content-Type"), ";")[0])
		if strings.HasSuffix(r.URL.Path, "/images/edits") {
			if err := r.ParseMultipartForm(1 << 20); err != nil || r.FormValue("prompt") != "on a table" || len(r.MultipartForm.File) != 1 {
				t.Errorf("%v %+v", err, r.MultipartForm)
			}
		}
		fmt.Fprint(w, `{"data":[{"b64_json":"`+png+`"}]}`)
	}))
	defer srv.Close()
	req := ImageRequest{Prompt: "on a table", Pictures: []Image{{Data: []byte("a"), MIME: "image/png"}}}
	got, _, err := GenerateImages(context.Background(), provider(t, "ai_openai"), srv.URL, "m", egress("X", "k"), req)
	if err != nil || len(got) != 1 || len(kinds) != 1 || !strings.HasSuffix(kinds[0], "/images/edits multipart/form-data") {
		t.Fatalf("%v %v %v", got, err, kinds)
	}
	if _, _, err = GenerateImages(context.Background(), provider(t, "ai_xai"), srv.URL, "m", egress("X", "k"), req); err == nil {
		t.Error("xAI starts from pictures")
	}
}
