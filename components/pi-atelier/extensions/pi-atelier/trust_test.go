package piatelier

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Pi-in-Go/PiG/extensions/sdk"
)

// testTrustHost speaks the PiG extension protocol over net.Pipe so tests can
// drive Extension() end-to-end with a real sdk.Context answering
// isProjectTrusted (true/false) or an old-host error.
type testTrustHost struct {
	t             *testing.T
	conn          net.Conn
	done          chan error
	trusted       bool
	oldHost       bool // rejects isProjectTrusted as unknown method
	eventHandlers map[string]int
	statuses      map[string]string
}

func startTestTrustHost(t *testing.T, cwd string, trusted, oldHost bool) *testTrustHost {
	t.Helper()
	c1, c2 := net.Pipe()
	h := &testTrustHost{
		t:             t,
		conn:          c1,
		done:          make(chan error, 1),
		trusted:       trusted,
		oldHost:       oldHost,
		eventHandlers: make(map[string]int),
		statuses:      make(map[string]string),
	}

	go func() {
		h.done <- sdk.ServeFactory(c2, Extension)
	}()

	var reg map[string]any
	for {
		f := h.readFrame()
		if f["type"] == "register" {
			reg = f
			break
		}
		if f["type"] == "call" {
			h.handleCallFrame(f)
			continue
		}
		if f["type"] == "notify" {
			h.handleNotifyFrame(f)
			continue
		}
		t.Fatalf("unexpected pre-register frame: %v", f["type"])
	}
	if regObj, ok := reg["register"].(map[string]any); ok {
		if handlers, ok := regObj["handlers"].([]any); ok {
			for _, item := range handlers {
				if hm, ok := item.(map[string]any); ok {
					ev, _ := hm["event"].(string)
					if idNum, ok := hm["handler_id"].(float64); ok && ev != "" {
						h.eventHandlers[ev] = int(idNum)
					}
				}
			}
		}
	}
	h.writeFrame(map[string]any{
		"type": "ready",
		"ready": map[string]any{
			"cwd":   cwd,
			"mode":  "tui",
			"width": 120,
			"state": map[string]any{"hasUI": true, "frontend": true},
		},
	})
	return h
}

func (h *testTrustHost) close() {
	h.t.Helper()
	h.writeFrame(map[string]any{
		"type":     "shutdown",
		"shutdown": map[string]any{"reason": "test"},
	})
	select {
	case <-h.done:
	case <-time.After(5 * time.Second):
		_ = h.conn.Close()
		h.t.Fatalf("extension did not shut down cleanly")
	}
	_ = h.conn.Close()
}

func (h *testTrustHost) writeFrame(v map[string]any) {
	h.t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		h.t.Fatal(err)
	}
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(raw)))
	if _, err := h.conn.Write(append(hdr[:], raw...)); err != nil {
		h.t.Fatal(err)
	}
}

func (h *testTrustHost) readFrame() map[string]any {
	h.t.Helper()
	_ = h.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var hdr [4]byte
	if _, err := io.ReadFull(h.conn, hdr[:]); err != nil {
		h.t.Fatalf("readFrame header: %v", err)
	}
	n := binary.BigEndian.Uint32(hdr[:])
	buf := make([]byte, n)
	if _, err := io.ReadFull(h.conn, buf); err != nil {
		h.t.Fatalf("readFrame body: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(buf, &out); err != nil {
		h.t.Fatalf("readFrame json: %v", err)
	}
	return out
}

func (h *testTrustHost) sendEvent(event string, data map[string]any) {
	h.t.Helper()
	hid, ok := h.eventHandlers[event]
	if !ok {
		h.t.Fatalf("no handler registered for %s (have %v)", event, h.eventHandlers)
	}
	reqID := "ev-" + event
	h.writeFrame(map[string]any{
		"type": "request",
		"id":   reqID,
		"request": map[string]any{
			"method":     "event",
			"event":      event,
			"handler_id": hid,
			"args":       data,
		},
	})
	for {
		f := h.readFrame()
		switch f["type"] {
		case "response":
			if f["id"] == reqID {
				return
			}
		case "call":
			h.handleCallFrame(f)
		case "notify":
			h.handleNotifyFrame(f)
		}
	}
}

func (h *testTrustHost) handleCallFrame(f map[string]any) {
	callID, _ := f["id"].(string)
	callObj, _ := f["call"].(map[string]any)
	method, _ := callObj["method"].(string)
	var result any = map[string]any{}
	var callErr map[string]any

	switch method {
	case "isProjectTrusted":
		if h.oldHost {
			callErr = map[string]any{"code": "unknown_method", "message": "unknown host method: isProjectTrusted"}
		} else {
			result = map[string]any{"trusted": h.trusted}
		}
	case "getActiveTools":
		result = map[string]any{"tools": []string{}}
	case "getAllTools":
		result = map[string]any{"tools": []any{}}
	case "getBranch":
		result = map[string]any{"entries": []any{}}
	case "ui.setStatus", "setStatus":
		if args, ok := callObj["args"].(map[string]any); ok {
			if k, ok := args["key"].(string); ok {
				if v, exists := args["text"]; exists {
					h.statuses[k], _ = v.(string)
				} else {
					delete(h.statuses, k)
				}
			}
		}
	}

	cr := map[string]any{"result": result}
	if callErr != nil {
		cr = map[string]any{"error": callErr}
	}
	h.writeFrame(map[string]any{
		"type":        "call_result",
		"id":          callID,
		"call_result": cr,
	})
}

func (h *testTrustHost) handleNotifyFrame(f map[string]any) {
	n, _ := f["notify"].(map[string]any)
	method, _ := n["method"].(string)
	if method == "setStatus" || method == "ui.setStatus" {
		if args, ok := n["args"].(map[string]any); ok {
			if k, ok := args["key"].(string); ok {
				if v, exists := args["text"]; exists {
					h.statuses[k], _ = v.(string)
				} else {
					delete(h.statuses, k)
				}
			}
		}
	}
}

func (h *testTrustHost) publishedState() PublishedState {
	h.t.Helper()
	raw, ok := h.statuses[StateStatusKey]
	if !ok {
		h.t.Fatalf("missing published status %q", StateStatusKey)
	}
	if !strings.HasPrefix(raw, StatePrefix) {
		h.t.Fatalf("unexpected status payload %q", raw)
	}
	var st PublishedState
	if err := json.Unmarshal([]byte(strings.TrimPrefix(raw, StatePrefix)), &st); err != nil {
		h.t.Fatalf("unmarshal PublishedState: %v", err)
	}
	return st
}

func TestProjectTrustGatesProjectConfig(t *testing.T) {
	cases := []struct {
		name        string
		trusted     bool
		oldHost     bool
		wantPreset  PresetName
		wantWarning int
	}{
		{
			name:        "trusted loads project pi-atelier.json",
			trusted:     true,
			wantPreset:  PresetMinimal,
			wantWarning: 65,
		},
		{
			name:        "untrusted ignores project pi-atelier.json",
			trusted:     false,
			wantPreset:  PresetEditorial,
			wantWarning: DefaultConfig().ContextWarning,
		},
		{
			name:        "old host without isProjectTrusted ignores project pi-atelier.json",
			oldHost:     true,
			wantPreset:  PresetEditorial,
			wantWarning: DefaultConfig().ContextWarning,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			agentDir := filepath.Join(root, "agent")
			repoDir := filepath.Join(root, "repo")
			if err := os.MkdirAll(agentDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(repoDir, ".git"), 0o755); err != nil {
				t.Fatal(err)
			}
			projCfgPath := filepath.Join(repoDir, ".pi", ConfigFileName)
			if err := os.MkdirAll(filepath.Dir(projCfgPath), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(projCfgPath, []byte(`{"preset":"minimal","contextWarning":65}`), 0o600); err != nil {
				t.Fatal(err)
			}

			t.Setenv("PIG_CODING_AGENT_DIR", agentDir)
			t.Setenv("PI_CODING_AGENT_DIR", agentDir)

			h := startTestTrustHost(t, repoDir, tc.trusted, tc.oldHost)
			defer h.close()

			h.sendEvent(sdk.EventSessionStart, map[string]any{})
			st := h.publishedState()
			if st.Config.Preset != tc.wantPreset {
				t.Fatalf("preset=%q, want %q", st.Config.Preset, tc.wantPreset)
			}
			if st.Config.ContextWarning != tc.wantWarning {
				t.Fatalf("contextWarning=%d, want %d", st.Config.ContextWarning, tc.wantWarning)
			}
		})
	}
}
