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
// functions, unsupported tool types are dropped, and sparse SSE streams gain
// the item events codex requires.
//
// No per-route or native-upstream signal reaches this transport: the
// transport factory takes no route arguments (byok_gateway.go byokProxy)
// and the Director strips the X-Tokless-Route header before RoundTrip, so
// the request carries only the upstream URL. Compat flattening is therefore
// gated on the one signal present in the payload itself: flattening (and
// the hosted-tool dropping it implies) only happens when namespace tools
// are present. Requests without namespace tools pass through byte for
// byte, so a native Responses upstream keeps its hosted tools
// (web_search and friends) untouched.
type responsesCompatTransport struct {
	inner http.RoundTripper
}

func (t *responsesCompatTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Final upstream path may carry a provider prefix (/api/v1/responses).
	if req.Method != http.MethodPost || (req.URL.Path != "/responses" && !strings.HasSuffix(req.URL.Path, "/responses")) {
		return t.inner.RoundTrip(req)
	}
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
	} else if resp.StatusCode == http.StatusOK && len(nsMap) > 0 && resp.Body != nil &&
		strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		// Non-streaming JSON responses need the same name restoration the
		// SSE fixup performs, otherwise flattened names leak to the caller.
		raw, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			return nil, err
		}
		body := raw
		if restored, ok := restoreResponsesJSON(raw, nsMap); ok {
			body = restored
		}
		resp.Body = io.NopCloser(bytes.NewReader(body))
		resp.ContentLength = int64(len(body))
		resp.Header.Del("Content-Length")
	}
	return resp, nil
}

// restoreResponsesJSON restores flattened function_call names in a
// non-streaming Responses API payload: each output item of type
// function_call whose name is a flattened "<namespace>__<name>" gets its
// original name back plus the namespace field. Numbers decode as
// json.Number so large integers survive the round trip. Reports whether
// anything changed; when nothing changed the caller keeps the original
// bytes.
func restoreResponsesJSON(raw []byte, nsMap map[string][2]string) ([]byte, bool) {
	if len(nsMap) == 0 {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var payload map[string]any
	if err := dec.Decode(&payload); err != nil {
		return nil, false
	}
	resp, _ := payload["response"].(map[string]any)
	container := payload
	if resp != nil {
		if _, ok := resp["output"]; ok {
			container = resp
		}
	}
	output, _ := container["output"].([]any)
	changed := false
	for _, it := range output {
		item, ok := it.(map[string]any)
		if !ok || item["type"] != "function_call" {
			continue
		}
		name, _ := item["name"].(string)
		if pair, ok := nsMap[name]; ok {
			item["namespace"] = pair[0]
			item["name"] = pair[1]
			changed = true
		}
	}
	if !changed {
		return nil, false
	}
	out, err := json.Marshal(payload)
	if err != nil {
		return nil, false
	}
	return out, true
}

// flattenResponsesTools rewrites the tools array for chat-only upstreams:
// namespace tools become flat functions named "<namespace>__<name>" and
// unsupported tool types are dropped.
//
// The rewrite only runs when namespace tools are present (see the
// transport comment: no per-route native signal is available). Without
// namespace tools there is nothing to flatten, so it reports no rewrite
// and the caller forwards the original bytes untouched: hosted tools such
// as web_search survive for native upstreams and no number in the payload
// is re-encoded.
//
// When a rewrite does run, only the tools array is spliced into the
// original bytes. Everything outside it stays byte for byte identical,
// and the tools entries decode with json.Number, so integers above 2^53
// are never corrupted by a float64 round trip.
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
	hasNamespace := false
	for _, entry := range tools {
		if tool, ok := entry.(map[string]any); ok && tool["type"] == "namespace" {
			hasNamespace = true
			break
		}
	}
	if !hasNamespace {
		return nil, nil, false
	}
	nsMap := make(map[string][2]string)
	seenPairs := make(map[[2]string]bool)
	used := make(map[string]bool)
	for _, entry := range tools {
		if tool, ok := entry.(map[string]any); ok && tool["type"] == "function" {
			if name, _ := tool["name"].(string); name != "" {
				used[name] = true
			}
		}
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
	flatRaw, err := json.Marshal(flat)
	if err != nil {
		return nil, nil, false
	}
	start, end, ok := toolsArraySpan(raw)
	if !ok {
		return nil, nil, false
	}
	out := make([]byte, 0, len(raw)-(end-start)+len(flatRaw))
	out = append(out, raw[:start]...)
	out = append(out, flatRaw...)
	out = append(out, raw[end:]...)
	return out, nsMap, true
}

// toolsArraySpan locates the top-level "tools" array value in a valid
// JSON object and returns its [start, end) byte span. The scan is string
// and escape aware and only matches a key at object depth 1.
func toolsArraySpan(raw []byte) (int, int, bool) {
	i := 0
	skipWS := func() {
		for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r') {
			i++
		}
	}
	scanString := func() bool {
		if i >= len(raw) || raw[i] != '"' {
			return false
		}
		i++
		for i < len(raw) {
			switch raw[i] {
			case '\\':
				i += 2
				continue
			case '"':
				i++
				return true
			}
			i++
		}
		return false
	}
	scanValue := func() bool {
		skipWS()
		if i >= len(raw) {
			return false
		}
		switch raw[i] {
		case '"':
			return scanString()
		case '{', '[':
			open := raw[i]
			closeCh := byte('}')
			if open == '[' {
				closeCh = ']'
			}
			depth := 0
			for i < len(raw) {
				switch raw[i] {
				case '"':
					if !scanString() {
						return false
					}
					continue
				case open:
					depth++
				case closeCh:
					depth--
					if depth == 0 {
						i++
						return true
					}
				}
				i++
			}
			return false
		default:
			for i < len(raw) && !strings.ContainsRune(",}] \t\n\r", rune(raw[i])) {
				i++
			}
			return true
		}
	}
	skipWS()
	if i >= len(raw) || raw[i] != '{' {
		return 0, 0, false
	}
	i++
	for {
		skipWS()
		if i >= len(raw) || raw[i] == '}' {
			return 0, 0, false
		}
		keyStart := i
		if !scanString() {
			return 0, 0, false
		}
		var key string
		if err := json.Unmarshal(raw[keyStart:i], &key); err != nil {
			return 0, 0, false
		}
		skipWS()
		if i >= len(raw) || raw[i] != ':' {
			return 0, 0, false
		}
		i++
		skipWS()
		valueStart := i
		if key == "tools" {
			if i >= len(raw) || raw[i] != '[' {
				return 0, 0, false
			}
			if !scanValue() {
				return 0, 0, false
			}
			return valueStart, i, true
		}
		if !scanValue() {
			return 0, 0, false
		}
		skipWS()
		if i < len(raw) && raw[i] == ',' {
			i++
			continue
		}
		return 0, 0, false
	}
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
	injected    bool
	accText     strings.Builder
	itemID      string
	// Per-output_index item tracking so a synthesized
	// response.output_item.done matches the real item it completes
	// (id, index and type) instead of a hardcoded index 0 carrying a
	// possibly unrelated function-call id.
	textIndex  int
	textItemID string
	items      map[int]sseItemState
	doneByIdx  map[int]bool
	addedByIdx map[int]bool
	eventBytes int
	rawLine    bool // current line exceeded the cap; passing through raw
	rawEvent   bool // current event exceeded a cap; passing through until blank line
}

type sseItemState struct {
	id  string
	typ string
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
		idx := intField(data, "output_index")
		b.textIndex = idx
		if iid := stringField(data, "item_id"); iid != "" {
			b.textItemID = iid
		}
		b.trackItem(idx, b.textItemID, "message")
		if !b.injected && !b.addedByIdx[idx] {
			// Inject the sparse-stream item events only when no real
			// output_item.added was seen for this output_index.
			b.injected = true
			id := b.textItemID
			if id == "" {
				id = "msg_compat"
				b.textItemID = id
			}
			b.itemID = id
			b.emitItemAdded(idx, id)
			b.emitContentPartAdded(idx, id)
		}
		if d, ok := data["delta"].(string); ok && b.accText.Len() < responsesCompatMaxTextBytes {
			if room := responsesCompatMaxTextBytes - b.accText.Len(); len(d) > room {
				d = d[:room]
			}
			b.accText.WriteString(d)
		}
		b.emitData(ev, dataIdx, data)
	case "response.output_item.added", "response.output_item.done", "response.content_part.added":
		b.sawItem = true
		idx := intField(data, "output_index")
		if typ == "response.output_item.done" {
			b.sawItemDone = true
			b.markDone(idx)
		}
		if typ == "response.output_item.added" {
			b.markAdded(idx)
		}
		item, _ := data["item"].(map[string]any)
		if item == nil {
			if iid, ok := data["item_id"].(string); ok && iid != "" {
				b.trackItem(idx, iid, "")
				if b.itemID == "" {
					b.itemID = iid
				}
			}
			b.emit(ev)
			return
		}
		iid, _ := item["id"].(string)
		ityp, _ := item["type"].(string)
		b.trackItem(idx, iid, ityp)
		if iid != "" && b.itemID == "" {
			b.itemID = iid
		}
		if ityp == "message" {
			b.textIndex = idx
			if iid != "" {
				b.textItemID = iid
			}
		}
		b.restoreFunctionCall(item)
		b.emitData(ev, dataIdx, data)
	case "response.completed":
		resp, _ := data["response"].(map[string]any)
		var output []any
		if resp != nil {
			output, _ = resp["output"].([]any)
			for _, it := range output {
				if m, ok := it.(map[string]any); ok {
					b.restoreFunctionCall(m)
				}
			}
		}
		if !b.doneSeen(b.textIndex) && (b.accText.Len() > 0 || len(output) == 0) {
			b.emitItemDone(b.accText.String())
		}
		if resp != nil && len(output) == 0 {
			resp["output"] = []any{b.messageItem("completed", b.accText.String())}
		}
		b.emitData(ev, dataIdx, data)
	default:
		b.emit(ev)
	}
}

func (b *sseFixupBody) restoreFunctionCall(item map[string]any) {
	if item["type"] != "function_call" {
		return
	}
	name, _ := item["name"].(string)
	if pair, ok := b.nsMap[name]; ok {
		item["namespace"] = pair[0]
		item["name"] = pair[1]
	}
}

func (b *sseFixupBody) trackItem(idx int, id, typ string) {
	if b.items == nil {
		b.items = make(map[int]sseItemState)
	}
	st := b.items[idx]
	if id != "" {
		st.id = id
	}
	if typ != "" {
		st.typ = typ
	}
	b.items[idx] = st
}

func (b *sseFixupBody) markDone(idx int) {
	if b.doneByIdx == nil {
		b.doneByIdx = make(map[int]bool)
	}
	b.doneByIdx[idx] = true
}

func (b *sseFixupBody) markAdded(idx int) {
	if b.addedByIdx == nil {
		b.addedByIdx = make(map[int]bool)
	}
	b.addedByIdx[idx] = true
}

func (b *sseFixupBody) doneSeen(idx int) bool {
	return b.doneByIdx[idx]
}

func (b *sseFixupBody) messageItem(status, text string) map[string]any {
	id := b.textItemID
	if id == "" {
		if st, ok := b.items[b.textIndex]; ok && st.typ == "message" && st.id != "" {
			id = st.id
		}
	}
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
		"type": "response.output_item.done", "output_index": b.textIndex,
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
