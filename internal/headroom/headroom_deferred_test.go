package headroom

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWatchdogNextDelayBackoffResetGiveUp(t *testing.T) {
	// Short runs back off exponentially and eventually give up, whether
	// the exit was an error or clean (policy does not distinguish).
	consecutive := 0
	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}
	for i, w := range want {
		var delay time.Duration
		var giveUp bool
		consecutive, delay, giveUp = watchdogNextDelay(consecutive, time.Second)
		if giveUp || delay != w {
			t.Fatalf("short run %d: delay=%v giveUp=%v, want %v/false", i+1, delay, giveUp, w)
		}
	}
	if _, _, giveUp := watchdogNextDelay(consecutive, time.Second); !giveUp {
		t.Fatal("fifth consecutive short run should give up")
	}
	// A long healthy run resets the counter.
	consecutive, delay, giveUp := watchdogNextDelay(4, watchdogHealthyRun)
	if consecutive != 0 || delay != watchdogBaseDelay || giveUp {
		t.Fatalf("healthy run: consecutive=%d delay=%v giveUp=%v", consecutive, delay, giveUp)
	}
}

func TestOpenDaemonLogRotatesAndAppends(t *testing.T) {
	prev := daemonLogLimit
	daemonLogLimit = 16
	t.Cleanup(func() { daemonLogLimit = prev })
	path := filepath.Join(t.TempDir(), "proxy.log")

	f, err := openDaemonLog(path)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("first\n")
	_ = f.Close()

	// Below cap: append, previous run survives.
	f, err = openDaemonLog(path)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("second-run-padding\n")
	_ = f.Close()
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "first") || !strings.Contains(string(raw), "second") {
		t.Fatalf("append lost content: %q", raw)
	}

	// Past cap: rotates to .1, fresh log starts empty.
	f, err = openDaemonLog(path)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("third\n")
	_ = f.Close()
	rotated, err := os.ReadFile(path + ".1")
	if err != nil || !strings.Contains(string(rotated), "first") {
		t.Fatalf("rotated log = %q, err=%v", rotated, err)
	}
	raw, _ = os.ReadFile(path)
	if string(raw) != "third\n" {
		t.Fatalf("fresh log = %q", raw)
	}
}

func TestFlattenResponsesToolsNameCollisions(t *testing.T) {
	raw := []byte(`{"tools":[
		{"type":"function","name":"a__b__c"},
		{"type":"namespace","name":"a__b","tools":[{"type":"function","name":"c"}]},
		{"type":"namespace","name":"a","tools":[{"type":"function","name":"b__c"}]},
		{"type":"namespace","name":"a","tools":[{"type":"function","name":"b__c"}]}]}`)
	out, nsMap, ok := flattenResponsesTools(raw)
	if !ok {
		t.Fatal("tools not found")
	}
	if len(nsMap) != 2 {
		t.Fatalf("nsMap = %v, want 2 unique flattened tools (exact dup dropped)", nsMap)
	}
	for flat, pair := range nsMap {
		if flat == "a__b__c" {
			t.Fatalf("flattened name collided with existing function: %v -> %v", flat, pair)
		}
	}
	if !strings.Contains(string(out), `"a__b__c__2"`) || !strings.Contains(string(out), `"a__b__c__3"`) {
		t.Fatalf("suffixed names missing: %s", out)
	}
}

func TestResponsesCompatBodyCap(t *testing.T) {
	called := false
	tr := &responsesCompatTransport{inner: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		called = true
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	big := strings.NewReader(strings.Repeat("x", responsesCompatMaxBodyBytes+1))
	req, _ := http.NewRequest(http.MethodPost, "http://upstream/v1/responses", big)
	if _, err := tr.RoundTrip(req); err == nil {
		t.Fatal("oversized body accepted")
	}
	if called {
		t.Fatal("oversized body reached upstream")
	}
}

func TestSSEFixupCapsAccumulatedText(t *testing.T) {
	delta := strings.Repeat("y", responsesCompatMaxTextBytes+1024)
	sse := "data: {\"type\":\"response.output_text.delta\",\"output_index\":0,\"item_id\":\"m\",\"delta\":\"" + delta + "\"}\n\n" +
		"data: {\"type\":\"response.completed\",\"response\":{\"output\":[]}}\n\n"
	out := fixupStream(t, sse)
	// The completed item text is capped; total output stays bounded near
	// delta (echoed once) + capped accumulation, not 2x delta + growth.
	if len(out) > len(delta)+responsesCompatMaxTextBytes+4096 {
		t.Fatalf("output %d bytes, accumulation not capped", len(out))
	}
	if !strings.Contains(out, "response.completed") {
		t.Fatal("completed event lost")
	}
}

func TestSSEFixupOverlongLineKeepsEventFraming(t *testing.T) {
	big := strings.Repeat("z", responsesCompatMaxLineBytes+16)
	rawLine := "data: {\"type\":\"response.output_text.delta\",\"output_index\":0,\"item_id\":\"m\",\"delta\":\"" + big + "\"}"
	sse := rawLine + "\n\n" +
		"data: {\"type\":\"response.completed\",\"response\":{\"output\":[]}}\n\n"
	out := fixupStream(t, sse)
	if !strings.HasPrefix(out, rawLine+"\n\n") {
		t.Fatalf("overlong event framing changed (out len %d)", len(out))
	}
}

func TestSSEFixupOverlongLineSplitAcrossChunksKeepsEventFraming(t *testing.T) {
	big := strings.Repeat("z", responsesCompatMaxLineBytes+(1<<20))
	eventLine := "event: response.output_text.delta"
	rawLine := "data: {\"type\":\"response.output_text.delta\",\"output_index\":0,\"item_id\":\"m\",\"delta\":\"" + big + "\"}"
	sse := eventLine + "\n" + rawLine + "\n\n" +
		"data: {\"type\":\"response.completed\",\"response\":{\"output\":[]}}\n\n"
	out := fixupStream(t, sse)
	if !strings.HasPrefix(out, eventLine+"\n"+rawLine+"\n\n") {
		t.Fatalf("split overlong event framing changed (out len %d)", len(out))
	}
}

func TestSSEFixupOversizedEventKeepsFraming(t *testing.T) {
	line := "data: " + strings.Repeat("q", 3<<20)
	event := line + "\n" + line + "\n" + line + "\n\n"
	sse := event + "data: {\"type\":\"response.completed\",\"response\":{\"output\":[]}}\n\n"
	out := fixupStream(t, sse)
	if !strings.HasPrefix(out, event) {
		t.Fatalf("oversized event framing changed (out len %d)", len(out))
	}
}
