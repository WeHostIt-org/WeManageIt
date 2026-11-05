package routes

import "testing"

func TestChatEventsAreFiltered(t *testing.T) {
	ev, ok := chatEvent(`step 3 WMI_EVENT {"type":"token","text":"Hel","node":"Agent","secret":"x"}`, false)
	if !ok || ev["text"] != "Hel" || ev["node"] != nil || ev["secret"] != nil {
		t.Fatalf("token: %v %v", ev, ok)
	}
	if _, ok := chatEvent(`WMI_EVENT {"type":"progress","value":3}`, true); ok {
		t.Fatal("other events must not reach a chat")
	}
	if _, ok := chatEvent(`plain output line`, true); ok {
		t.Fatal("output must not reach a chat")
	}
	ev, _ = chatEvent(`WMI_EVENT {"type":"approval","tool":"restart","approvalId":"a1"}`, false)
	if ev["approvalId"] != nil {
		t.Fatal("a public chat must not see approval IDs")
	}
	ev, _ = chatEvent(`WMI_EVENT {"type":"approval","tool":"restart","approvalId":"a1"}`, true)
	if ev["approvalId"] != "a1" {
		t.Fatal("a signed-in chat sees the approval ID")
	}
}

func TestChatReply(t *testing.T) {
	for raw, want := range map[string]string{
		`{"output":"Hi there","usage":{}}`:         "Hi there",
		`[{"json":{"output":"From items"}}]`:       "From items",
		`[{"output":"First"},{"output":"Second"}]`: "First",
		`"Just text"`:                           "Just text",
		`not json`:                              "not json",
		`{"n":1}`:                               "{\n  \"n\": 1\n}",
		`{"json":{"text":"T"},"pairedItem":{}}`: "T",
	} {
		if got := chatReply([]byte(raw)); got != want {
			t.Errorf("%s: got %q, want %q", raw, got, want)
		}
	}
}
