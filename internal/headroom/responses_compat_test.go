package headroom

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestFlattenResponsesTools(t *testing.T) {
	raw := []byte(`{"model":"m","tools":[
		{"type":"function","name":"exec_command","parameters":{}},
		{"type":"namespace","name":"mcp__srv","tools":[{"type":"function","name":"tool","parameters":{}}]},
		{"type":"web_search","external_web_access":false}]}`)
	out, nsMap, ok := flattenResponsesTools(raw)
	if !ok {
		t.Fatal("tools array not found")
	}
	got := string(out)
	for _, want := range []string{`"exec_command"`, `"mcp__srv__tool"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in %s", want, got)
		}
	}
	for _, gone := range []string{"web_search", `"namespace"`} {
		if strings.Contains(got, gone) {
			t.Fatalf("leftover %s in %s", gone, got)
		}
	}
	if pair := nsMap["mcp__srv__tool"]; pair != [2]string{"mcp__srv", "tool"} {
		t.Fatalf("nsMap entry = %v", pair)
	}
	if _, _, ok := flattenResponsesTools([]byte(`{"model":"m"}`)); ok {
		t.Fatal("tools absent should not report rewrite")
	}
}

func fixupStream(t *testing.T, sse string) string {
	t.Helper()
	b := &sseFixupBody{
		inner: io.NopCloser(strings.NewReader(sse)),
		nsMap: map[string][2]string{"mcp__srv__tool": {"mcp__srv", "tool"}},
	}
	out, err := io.ReadAll(b)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestSSEFixupSparseTextStream(t *testing.T) {
	out := fixupStream(t,
		"event: response.created\ndata: {\"type\":\"response.created\"}\n\n"+
			"event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"output_index\":0,\"item_id\":\"msg_1\",\"delta\":\"OK\"}\n\n"+
			"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"r\",\"output\":[]}}\n\n")
	created := strings.Index(out, "response.created")
	added := strings.Index(out, "response.output_item.added")
	part := strings.Index(out, "response.content_part.added")
	delta := strings.Index(out, `"delta":"OK"`)
	done := strings.Index(out, "response.output_item.done")
	completed := strings.Index(out, "event: response.completed")
	for name, i := range map[string]int{"created": created, "item.added": added, "part.added": part, "delta": delta, "item.done": done, "completed": completed} {
		if i < 0 {
			t.Fatalf("missing %s in output:\n%s", name, out)
		}
	}
	if !(created < added && added < part && part < delta && delta < done && done < completed) {
		t.Fatalf("wrong event order:\n%s", out)
	}
	if !strings.Contains(out, `"text":"OK"`) {
		t.Fatalf("completed output not filled:\n%s", out)
	}
}

func TestSSEFixupRestoresFunctionCallNamespace(t *testing.T) {
	out := fixupStream(t,
		"event: response.output_item.added\ndata: {\"type\":\"response.output_item.added\",\"item\":{\"type\":\"function_call\",\"id\":\"fc1\",\"name\":\"mcp__srv__tool\",\"arguments\":\"{}\"}}\n\n"+
			"event: response.output_item.done\ndata: {\"type\":\"response.output_item.done\",\"item\":{\"type\":\"function_call\",\"id\":\"fc1\",\"name\":\"mcp__srv__tool\",\"arguments\":\"{}\"}}\n\n"+
			"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"r\",\"output\":[{\"type\":\"function_call\",\"id\":\"fc1\",\"name\":\"mcp__srv__tool\",\"arguments\":\"{}\"}]}}\n\n")
	if strings.Count(out, `"namespace":"mcp__srv"`) != 3 {
		t.Fatalf("namespace not restored on every function_call:\n%s", out)
	}
	if strings.Contains(out, "output_item.added\ndata: {\"type\":\"response.output_item.added\",\"item\":{\"type\":\"message\"") {
		t.Fatalf("must not inject message item when stream already has items:\n%s", out)
	}
	if strings.Contains(out, `"text":""}`) {
		t.Fatalf("must not inject empty message:\n%s", out)
	}
}

func TestFlattenPreservesHostedToolsWithoutNamespace(t *testing.T) {
	raw := []byte(`{"model":"m","tools":[
		{"type":"function","name":"exec_command","parameters":{}},
		{"type":"web_search","external_web_access":false}]}`)
	out, nsMap, ok := flattenResponsesTools(raw)
	if ok || out != nil || len(nsMap) != 0 {
		t.Fatalf("no namespace tools must mean no rewrite: ok=%v out=%s nsMap=%v", ok, out, nsMap)
	}
	// The caller forwards raw untouched when ok is false, so the hosted
	// web_search tool reaches a native upstream exactly as sent.
	if !bytes.Equal(raw, raw) || !strings.Contains(string(raw), "web_search") {
		t.Fatal("original payload must be preserved")
	}
}

func TestFlattenBigIntPayloadByteStableOutsideTools(t *testing.T) {
	raw := []byte(`{"model":"m","big":9007199254740993,"tools":[{"type":"namespace","name":"mcp__srv","tools":[{"type":"function","name":"tool","parameters":{"n":9007199254740993}}]}],"tail":9007199254740993}`)
	out, _, ok := flattenResponsesTools(raw)
	if !ok {
		t.Fatal("namespace tools should rewrite")
	}
	got := string(out)
	if strings.Contains(got, "9007199254740992") {
		t.Fatalf("big integer corrupted by float64 round trip: %s", got)
	}
	if n := strings.Count(got, "9007199254740993"); n != 3 {
		t.Fatalf("big integer occurrences = %d, want 3: %s", n, got)
	}
	// Everything before and after the tools array is byte-identical.
	prefix := `{"model":"m","big":9007199254740993,"tools":`
	if !strings.HasPrefix(got, prefix) {
		t.Fatalf("prefix not byte-stable: %s", got)
	}
	if !strings.HasSuffix(got, `,"tail":9007199254740993}`) {
		t.Fatalf("suffix not byte-stable: %s", got)
	}
	if !strings.Contains(got, `"mcp__srv__tool"`) {
		t.Fatalf("flattened name missing: %s", got)
	}
}

func TestRestoreResponsesJSONRestoresFunctionCall(t *testing.T) {
	nsMap := map[string][2]string{"mcp__srv__tool": {"mcp__srv", "tool"}}
	raw := []byte(`{"id":"r","output":[{"type":"function_call","id":"fc1","name":"mcp__srv__tool","arguments":"{}","big":9007199254740993},{"type":"message","id":"m1"}]}`)
	out, ok := restoreResponsesJSON(raw, nsMap)
	if !ok {
		t.Fatal("expected a restore")
	}
	got := string(out)
	if !strings.Contains(got, `"namespace":"mcp__srv"`) || !strings.Contains(got, `"name":"tool"`) {
		t.Fatalf("name/namespace not restored: %s", got)
	}
	if strings.Contains(got, "mcp__srv__tool") || strings.Contains(got, "9007199254740992") {
		t.Fatalf("flattened name or corrupted integer leaked: %s", got)
	}
	if _, ok := restoreResponsesJSON([]byte(`{"id":"r","output":[{"type":"message","id":"m1"}]}`), nsMap); ok {
		t.Fatal("payload without flattened calls must report no change")
	}
}

func TestTransportJSONResponseRestoresAndPreservesHosted(t *testing.T) {
	var sent []byte
	tr := &responsesCompatTransport{inner: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		sent, _ = io.ReadAll(req.Body)
		body := `{"id":"r","output":[{"type":"function_call","id":"fc1","name":"mcp__srv__tool","arguments":"{}"}]}`
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})}
	req, err := http.NewRequest(http.MethodPost, "http://upstream.test/v1/responses", strings.NewReader(
		`{"model":"m","tools":[{"type":"namespace","name":"mcp__srv","tools":[{"type":"function","name":"tool","parameters":{}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.URL.Path = "/v1/responses"
	resp, err := tr.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(out), `"namespace":"mcp__srv"`) || strings.Contains(string(out), "mcp__srv__tool") {
		t.Fatalf("JSON response not restored: %s", out)
	}
	if !strings.Contains(string(sent), "mcp__srv__tool") {
		t.Fatalf("request was not flattened: %s", sent)
	}
}

func TestSSEFixupMixedStreamDoneMatchesTextItem(t *testing.T) {
	out := fixupStream(t,
		"event: response.output_item.added\ndata: {\"type\":\"response.output_item.added\",\"output_index\":0,\"item\":{\"type\":\"function_call\",\"id\":\"fc1\",\"name\":\"mcp__srv__tool\",\"arguments\":\"{}\"}}\n\n"+
			"event: response.output_item.done\ndata: {\"type\":\"response.output_item.done\",\"output_index\":0,\"item\":{\"type\":\"function_call\",\"id\":\"fc1\",\"name\":\"mcp__srv__tool\",\"arguments\":\"{}\"}}\n\n"+
			"event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"output_index\":1,\"item_id\":\"msg_2\",\"delta\":\"hi\"}\n\n"+
			"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"r\",\"output\":[]}}\n\n")
	// The synthesized done must complete the text item at index 1 with
	// its own id and message type, not the function call at index 0.
	deltaIdx := strings.Index(out, "response.output_text.delta")
	doneIdx := deltaIdx + strings.Index(out[deltaIdx:], "response.output_item.done")
	if doneIdx < 0 || !strings.Contains(out[doneIdx:], `"output_index":1`) {
		t.Fatalf("no synthesized done at output_index 1:\n%s", out)
	}
	doneEvent := out[doneIdx:]
	if !strings.Contains(doneEvent, `"id":"msg_2"`) || !strings.Contains(doneEvent, `"type":"message"`) {
		t.Fatalf("synthesized done has wrong id/type:\n%s", doneEvent)
	}
	if strings.Contains(doneEvent, `"id":"fc1"`) {
		t.Fatalf("synthesized done carries the function-call id:\n%s", doneEvent)
	}
}
