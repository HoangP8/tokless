package headroom

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// Bounds for the compat adapter: request bodies are buffered for tool
// flattening and SSE text is accumulated for the completed item, so both
// need caps against a runaway client or upstream.
const (
	responsesCompatMaxBodyBytes  = 64 << 20
	responsesCompatMaxLineBytes  = 4 << 20
	responsesCompatMaxEventBytes = 8 << 20
	responsesCompatMaxTextBytes  = 8 << 20
)

// Wrap the gateway transport at init time so byok_gateway.go stays untouched:
// only Responses API paths see the adapter, and the gateway already rejects
// paths that do not match the route protocol.
func init() {
	inner := byokTransportFactory
	byokTransportFactory = func() http.RoundTripper {
		return &responsesCompatTransport{inner: inner()}
	}
}

// responsesCompatTransport adapts OpenAI Responses API traffic for upstreams
// that only understand plain chat payloads: codex namespace tools become flat
// functions, other tool types sent with them are dropped, and sparse SSE
// streams gain the item events codex requires.
type responsesCompatTransport struct {
	inner http.RoundTripper
}

func (t *responsesCompatTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Final upstream path may carry a provider prefix (/api/v1/responses).
	if req.Method != http.MethodPost || (req.URL.Path != "/responses" && !strings.HasSuffix(req.URL.Path, "/responses")) {
		return t.inner.RoundTrip(req)
	}
	// The transport then negotiates gzip itself and decodes the reply.
	req.Header.Del("Accept-Encoding")
	var nsMap map[string][2]string
	if req.Body != nil {
		raw, err := io.ReadAll(io.LimitReader(req.Body, responsesCompatMaxBodyBytes+1))
		_ = req.Body.Close()
		if err != nil {
			return nil, err
		}
		if len(raw) > responsesCompatMaxBodyBytes {
			return nil, fmt.Errorf("responses request body exceeds %d bytes", responsesCompatMaxBodyBytes)
		}
		body := raw
		if rewritten, m, ok := flattenResponsesTools(raw); ok {
			body, nsMap = rewritten, m
		}
		req.Body = io.NopCloser(bytes.NewReader(body))
		req.GetBody = func() (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(body)), nil
		}
		req.ContentLength = int64(len(body))
		req.Header.Del("Content-Length")
	}
	resp, err := t.inner.RoundTrip(req)
	if err != nil || resp == nil {
		return resp, err
	}
	if resp.StatusCode == http.StatusOK && strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		resp.Body = &sseFixupBody{inner: resp.Body, nsMap: nsMap}
		resp.ContentLength = -1
		resp.Header.Del("Content-Length")
	} else if resp.StatusCode == http.StatusOK && len(nsMap) > 0 && strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		raw, err := io.ReadAll(io.LimitReader(resp.Body, responsesCompatMaxBodyBytes+1))
		_ = resp.Body.Close()
		if err != nil {
			return nil, err
		}
		if len(raw) > responsesCompatMaxBodyBytes {
			return nil, fmt.Errorf("responses body exceeds %d bytes", responsesCompatMaxBodyBytes)
		}
		body := restoreResponsesJSON(raw, nsMap)
		resp.Body = io.NopCloser(bytes.NewReader(body))
		resp.ContentLength = int64(len(body))
		resp.Header.Del("Content-Length")
	}
	return resp, nil
}

// restoreResponsesJSON undoes the tool flattening in a non-streaming response.
// It returns raw itself when nothing needs restoring.
func restoreResponsesJSON(raw []byte, nsMap map[string][2]string) []byte {
	var payload map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&payload) != nil {
		return raw
	}
	output, _ := payload["output"].([]any)
	changed := false
	for _, it := range output {
		if item, ok := it.(map[string]any); ok && restoreFunctionCall(item, nsMap) {
			changed = true
		}
	}
	if !changed {
		return raw
	}
	out, err := json.Marshal(payload)
	if err != nil {
		return raw
	}
	return out
}

// flattenResponsesTools rewrites the tools array for chat-only upstreams:
// namespace tools become flat functions named "<namespace>__<name>" and
// unsupported tool types are dropped. Without namespace tools it reports no
// rewrite, so the caller forwards the original bytes.
func flattenResponsesTools(raw []byte) ([]byte, map[string][2]string, bool) {
	var payload map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // preserve large integers exactly on re-marshal
	if err := dec.Decode(&payload); err != nil {
		return nil, nil, false
	}
	tools, ok := payload["tools"].([]any)
	if !ok {
		return nil, nil, false
	}
	nsMap := make(map[string][2]string)
	seenPairs := make(map[[2]string]bool)
	used := make(map[string]bool)
	hasNamespace := false
	for _, entry := range tools {
		tool, _ := entry.(map[string]any)
		switch tool["type"] {
		case "function":
			if name, _ := tool["name"].(string); name != "" {
				used[name] = true
			}
		case "namespace":
			hasNamespace = true
		}
	}
	if !hasNamespace {
		return nil, nil, false
	}
	flat := make([]any, 0, len(tools))
	for _, entry := range tools {
		tool, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		switch tool["type"] {
		case "function":
			flat = append(flat, tool)
		case "namespace":
			name, _ := tool["name"].(string)
			sub, _ := tool["tools"].([]any)
			for _, s := range sub {
				st, ok := s.(map[string]any)
				if !ok || st["type"] != "function" {
					continue
				}
				orig, _ := st["name"].(string)
				if name == "" || orig == "" {
					continue
				}
				clone := make(map[string]any, len(st)+1)
				for k, v := range st {
					clone[k] = v
				}
				if seenPairs[[2]string{name, orig}] {
					continue // exact duplicate namespace tool
				}
				seenPairs[[2]string{name, orig}] = true
				flatName := name + "__" + orig
				// Collisions: an existing flat function, or another
				// namespace pair flattening to the same name
				// (a__b/c vs a/b__c). Suffix until unique so the
				// restore map stays unambiguous.
				for i := 2; used[flatName]; i++ {
					flatName = name + "__" + orig + "__" + strconv.Itoa(i)
				}
				used[flatName] = true
				clone["name"] = flatName
				nsMap[flatName] = [2]string{name, orig}
				flat = append(flat, clone)
			}
		}
	}
	payload["tools"] = flat
	out, err := json.Marshal(payload)
	if err != nil {
		return nil, nil, false
	}
	return out, nsMap, true
}

// sseFixupBody repairs sparse Responses API SSE streams while they stream:
// item/content part events get injected around text deltas, namespace fields
// are restored on flattened function calls, and the stream ends with a
// completed output item.
type sseFixupBody struct {
	inner       io.ReadCloser
	nsMap       map[string][2]string
	out         bytes.Buffer
	acc         []byte
	event       []string
	readErr     error
	sawItem     bool
	sawItemDone bool
	sawOther    bool // non-message item, such as a function call
	injected    bool
	accText     strings.Builder
	itemID      string
	itemIndex   int
	eventBytes  int
	rawLine     bool // current line exceeded the cap; passing through raw
	rawEvent    bool // current event exceeded a cap; passing through until blank line
}

func (b *sseFixupBody) Close() error {
	return b.inner.Close()
}

func (b *sseFixupBody) Read(p []byte) (int, error) {
	for b.out.Len() == 0 {
		if b.readErr != nil {
			if len(b.event) > 0 {
				b.transform(b.event)
				b.event = nil
			}
			if b.out.Len() == 0 {
				return 0, b.readErr
			}
			break
		}
		chunk := make([]byte, 32*1024)
		n, err := b.inner.Read(chunk)
		if n > 0 {
			b.feed(chunk[:n])
		}
		if err != nil {
			if len(b.acc) > 0 {
				if b.rawLine || b.rawEvent {
					b.out.Write(b.acc)
				} else {
					b.feedLine(string(b.acc))
				}
				b.acc = nil
			}
			b.readErr = err
		}
	}
	return b.out.Read(p)
}

func (b *sseFixupBody) feed(chunk []byte) {
	b.acc = append(b.acc, chunk...)
	for {
		i := bytes.IndexByte(b.acc, '\n')
		if i < 0 {
			if len(b.acc) > responsesCompatMaxLineBytes {
				// Overlong line: flush accumulated event and the line so
				// far raw, then pass the rest of the line through untouched.
				b.enterRawEvent()
				b.out.Write(b.acc)
				b.acc = nil
				b.rawLine = true
			}
			return
		}
		line := b.acc[:i+1]
		b.acc = append([]byte(nil), b.acc[i+1:]...)
		if b.rawLine {
			b.out.Write(line)
			b.rawLine = false
			continue
		}
		if b.rawEvent {
			b.out.Write(line)
			if len(bytes.TrimSpace(line)) == 0 {
				b.rawEvent = false
			}
			continue
		}
		if len(line) > responsesCompatMaxLineBytes {
			b.enterRawEvent()
			b.out.Write(line)
			continue
		}
		b.feedLine(string(bytes.TrimRight(line[:len(line)-1], "\r")))
	}
}

func (b *sseFixupBody) feedLine(line string) {
	if strings.TrimSpace(line) == "" {
		if len(b.event) > 0 {
			b.transform(b.event)
			b.event = nil
			b.eventBytes = 0
		}
		return
	}
	b.eventBytes += len(line) + 1
	if b.eventBytes > responsesCompatMaxEventBytes {
		// Oversized event: emit accumulated lines raw and pass the rest
		// through until the blank line that ends it.
		b.enterRawEvent()
		b.out.WriteString(line)
		b.out.WriteByte('\n')
		return
	}
	b.event = append(b.event, line)
}

// enterRawEvent flushes the current event without its terminating blank
// line and marks the event as pass-through, so an oversized event keeps
// its original framing instead of being split or merged with the next one.
func (b *sseFixupBody) enterRawEvent() {
	for _, ln := range b.event {
		b.out.WriteString(ln)
		b.out.WriteByte('\n')
	}
	b.event = nil
	b.eventBytes = 0
	b.rawEvent = true
}

func (b *sseFixupBody) transform(ev []string) {
	dataIdx := -1
	payload := ""
	for i, ln := range ev {
		if strings.HasPrefix(ln, "data:") {
			dataIdx = i
			payload = strings.TrimSpace(strings.TrimPrefix(ln, "data:"))
			break
		}
	}
	var data map[string]any
	if dataIdx < 0 || json.Unmarshal([]byte(payload), &data) != nil {
		b.emit(ev)
		return
	}
	typ, _ := data["type"].(string)
	switch typ {
	case "response.output_text.delta":
		if !b.sawItem && !b.injected {
			b.injected = true
			b.itemID = stringField(data, "item_id")
			if b.itemID == "" {
				b.itemID = "msg_compat"
			}
			b.itemIndex = intField(data, "output_index")
			b.emitItemAdded(b.itemIndex, b.itemID)
			b.emitContentPartAdded(b.itemIndex, b.itemID)
		}
		if d, ok := data["delta"].(string); ok && b.accText.Len() < responsesCompatMaxTextBytes {
			if room := responsesCompatMaxTextBytes - b.accText.Len(); len(d) > room {
				d = d[:room]
			}
			b.accText.WriteString(d)
		}
		b.emitData(ev, dataIdx, data)
	case "response.output_item.added", "response.output_item.done", "response.content_part.added":
		item, _ := data["item"].(map[string]any)
		if item != nil && item["type"] != "message" {
			b.sawOther = true
			restoreFunctionCall(item, b.nsMap)
			b.emitData(ev, dataIdx, data)
			return
		}
		b.sawItem = true
		b.itemIndex = intField(data, "output_index")
		if typ == "response.output_item.done" {
			b.sawItemDone = true
		}
		if item == nil {
			if iid, ok := data["item_id"].(string); ok && iid != "" && b.itemID == "" {
				b.itemID = iid
			}
			b.emit(ev)
			return
		}
		if iid, ok := item["id"].(string); ok && iid != "" && b.itemID == "" {
			b.itemID = iid
		}
		b.emitData(ev, dataIdx, data)
	case "response.completed":
		resp, _ := data["response"].(map[string]any)
		var output []any
		if resp != nil {
			output, _ = resp["output"].([]any)
			for _, it := range output {
				if m, ok := it.(map[string]any); ok {
					restoreFunctionCall(m, b.nsMap)
				}
			}
		}
		synthesize := b.accText.Len() > 0 || (len(output) == 0 && !b.sawOther)
		if !b.sawItemDone && synthesize {
			b.emitItemDone(b.accText.String())
		}
		if resp != nil && len(output) == 0 && synthesize {
			resp["output"] = []any{b.messageItem("completed", b.accText.String())}
		}
		b.emitData(ev, dataIdx, data)
	default:
		b.emit(ev)
	}
}

func restoreFunctionCall(item map[string]any, nsMap map[string][2]string) bool {
	name, _ := item["name"].(string)
	pair, ok := nsMap[name]
	if !ok || item["type"] != "function_call" {
		return false
	}
	item["namespace"], item["name"] = pair[0], pair[1]
	return true
}

func (b *sseFixupBody) messageItem(status, text string) map[string]any {
	id := b.itemID
	if id == "" {
		id = "msg_compat"
	}
	return map[string]any{
		"type":   "message",
		"id":     id,
		"role":   "assistant",
		"status": status,
		"content": []any{map[string]any{
			"type": "output_text", "text": text, "annotations": []any{},
		}},
	}
}

func (b *sseFixupBody) emitItemAdded(idx int, id string) {
	b.emitTyped(map[string]any{
		"type": "response.output_item.added", "output_index": idx,
		"item": map[string]any{
			"type": "message", "id": id, "role": "assistant",
			"status": "in_progress", "content": []any{},
		},
	})
}

func (b *sseFixupBody) emitContentPartAdded(idx int, id string) {
	b.emitTyped(map[string]any{
		"type": "response.content_part.added", "item_id": id,
		"output_index": idx, "content_index": 0,
		"part": map[string]any{
			"type": "output_text", "text": "", "annotations": []any{},
		},
	})
}

func (b *sseFixupBody) emitItemDone(text string) {
	b.emitTyped(map[string]any{
		"type": "response.output_item.done", "output_index": b.itemIndex,
		"item": b.messageItem("completed", text),
	})
}

func (b *sseFixupBody) emitData(ev []string, idx int, data map[string]any) {
	payload, err := json.Marshal(data)
	if err != nil {
		b.emit(ev)
		return
	}
	cp := append([]string(nil), ev...)
	cp[idx] = "data: " + string(payload)
	b.emit(cp)
}

func (b *sseFixupBody) emit(lines []string) {
	for _, ln := range lines {
		b.out.WriteString(ln)
		b.out.WriteByte('\n')
	}
	b.out.WriteByte('\n')
}

func (b *sseFixupBody) emitTyped(data map[string]any) {
	payload, err := json.Marshal(data)
	if err != nil {
		return
	}
	typ, _ := data["type"].(string)
	b.emit([]string{"event: " + typ, "data: " + string(payload)})
}

func stringField(data map[string]any, key string) string {
	s, _ := data[key].(string)
	return s
}

func intField(data map[string]any, key string) int {
	if f, ok := data[key].(float64); ok {
		return int(f)
	}
	return 0
}
