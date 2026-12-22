package headroom

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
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
	for _, untouched := range []string{`{"model":"m"}`, `{"model":"m","tools":[{"type":"function","name":"a"},{"type":"web_search"}]}`} {
		if _, _, ok := flattenResponsesTools([]byte(untouched)); ok {
			t.Fatalf("rewrote a request without namespace tools: %s", untouched)
		}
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

func TestSSEFixupTextAfterFunctionCall(t *testing.T) {
	out := fixupStream(t,
		"data: {\"type\":\"response.output_item.done\",\"output_index\":0,\"item\":{\"type\":\"function_call\",\"id\":\"fc1\",\"name\":\"mcp__srv__tool\"}}\n\n"+
			"data: {\"type\":\"response.output_text.delta\",\"output_index\":1,\"item_id\":\"msg_2\",\"delta\":\"hi\"}\n\n"+
			"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"r\",\"output\":[]}}\n\n")
	done := out[strings.LastIndex(out, "event: response.output_item.done"):]
	if !strings.Contains(done, `"output_index":1`) || !strings.Contains(done, `"id":"msg_2"`) || strings.Contains(done, "fc1") {
		t.Fatalf("synthesized done does not match the text item:\n%s", out)
	}
}

func TestSSEFixupCallOnlyStreamGetsNoMessage(t *testing.T) {
	out := fixupStream(t,
		"data: {\"type\":\"response.output_item.added\",\"output_index\":1,\"item\":{\"type\":\"function_call\",\"id\":\"fc1\",\"name\":\"mcp__srv__tool\"}}\n\n"+
			"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"r\",\"output\":[]}}\n\n")
	if strings.Contains(out, `"message"`) {
		t.Fatalf("injected a message into a call-only stream:\n%s", out)
	}
}

func TestResponsesCompatRestoresNamesInReplies(t *testing.T) {
	const call = `{"type":"function_call","id":"fc1","name":"mcp__srv__tool","arguments":"{}"}`
	for contentType, body := range map[string]string{
		"application/json":  `{"id":"r","big":9007199254740993,"output":[` + call + `]}`,
		"text/event-stream": "data: {\"type\":\"response.output_item.done\",\"item\":" + call + "}\n\n",
	} {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if sent, _ := io.ReadAll(r.Body); !strings.Contains(string(sent), "mcp__srv__tool") {
				t.Errorf("request not flattened: %s", sent)
			}
			w.Header().Set("Content-Type", contentType)
			w.Header().Set("Content-Encoding", "gzip")
			z := gzip.NewWriter(w)
			_, _ = z.Write([]byte(body))
			_ = z.Close()
		}))
		defer upstream.Close()
		req, err := http.NewRequest(http.MethodPost, upstream.URL+"/v1/responses", strings.NewReader(
			`{"tools":[{"type":"namespace","name":"mcp__srv","tools":[{"type":"function","name":"tool"}]}]}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Accept-Encoding", "zstd,gzip")
		resp, err := (&responsesCompatTransport{inner: &http.Transport{}}).RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, err := io.ReadAll(resp.Body)
		if err != nil || !strings.Contains(string(out), `"namespace":"mcp__srv"`) || !strings.Contains(string(out), `"name":"tool"`) || strings.Contains(string(out), "9007199254740992") {
			t.Errorf("%s reply = %s, %v", contentType, out, err)
		}
	}
}
