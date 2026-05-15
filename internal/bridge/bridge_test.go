package bridge

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"ha-power/internal/config"
	"ha-power/internal/power"
	"ha-power/internal/sysinfo"
)

// fakeHA is just enough Home Assistant to walk the bridge through
// ensureButtons, accept REST state pushes, and let tests inject button-
// press state_changed events.
type fakeHA struct {
	t *testing.T

	writeMu sync.Mutex

	mu     sync.Mutex
	conn   *websocket.Conn
	states map[string]string // entity_id → state
	subID  uint64

	mu2          sync.Mutex
	postedStates []postedState
}

type postedState struct {
	EntityID string
	Body     map[string]any
}

func (f *fakeHA) write(v any) error {
	f.mu.Lock()
	c := f.conn
	f.mu.Unlock()
	if c == nil {
		return nil
	}
	f.writeMu.Lock()
	defer f.writeMu.Unlock()
	return c.WriteJSON(v)
}

func newFakeHA(t *testing.T) (string, *fakeHA) {
	f := &fakeHA{t: t, states: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/websocket", func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{}
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			t.Fatalf("upgrade: %v", err)
		}
		f.mu.Lock()
		f.conn = c
		f.mu.Unlock()
		_ = f.write(map[string]any{"type": "auth_required"})
		var auth map[string]any
		if err := c.ReadJSON(&auth); err != nil {
			return
		}
		_ = f.write(map[string]any{"type": "auth_ok"})
		f.loop()
	})
	mux.HandleFunc("/api/states/", func(w http.ResponseWriter, r *http.Request) {
		// REST sensor push.
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", 405)
			return
		}
		entityID := strings.TrimPrefix(r.URL.Path, "/api/states/")
		body, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(body, &m)
		f.mu2.Lock()
		f.postedStates = append(f.postedStates, postedState{EntityID: entityID, Body: m})
		f.mu2.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"entity_id":"` + entityID + `"}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL, f
}

func (f *fakeHA) loop() {
	for {
		_, data, err := f.conn.ReadMessage()
		if err != nil {
			return
		}
		var m map[string]any
		if err := json.Unmarshal(data, &m); err != nil {
			continue
		}
		id, _ := m["id"].(float64)
		switch m["type"] {
		case "get_states":
			f.mu.Lock()
			var out []map[string]any
			for k, v := range f.states {
				out = append(out, map[string]any{"entity_id": k, "state": v})
			}
			f.mu.Unlock()
			b, _ := json.Marshal(out)
			_ = f.write(map[string]any{
				"id": id, "type": "result", "success": true, "result": json.RawMessage(b),
			})
		case "input_button/create":
			name, _ := m["name"].(string)
			f.mu.Lock()
			f.states["input_button."+name] = "unknown"
			f.mu.Unlock()
			_ = f.write(map[string]any{
				"id": id, "type": "result", "success": true,
			})
		case "subscribe_events":
			f.mu.Lock()
			f.subID = uint64(id)
			f.mu.Unlock()
			_ = f.write(map[string]any{
				"id": id, "type": "result", "success": true,
			})
		case "unsubscribe_events":
			_ = f.write(map[string]any{
				"id": id, "type": "result", "success": true,
			})
		}
	}
}

// PressButton fires a state_changed event that looks like a fresh button
// press: old_state has the previous timestamp, new_state has a newer one.
func (f *fakeHA) PressButton(entityID string) {
	f.mu.Lock()
	id := f.subID
	prev := f.states[entityID]
	if prev == "" {
		prev = "unknown"
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	f.states[entityID] = now
	c := f.conn
	f.mu.Unlock()
	if c == nil || id == 0 {
		return
	}
	_ = f.write(map[string]any{
		"id":   id,
		"type": "event",
		"event": map[string]any{
			"event_type": "state_changed",
			"data": map[string]any{
				"entity_id": entityID,
				"old_state": map[string]any{"entity_id": entityID, "state": prev},
				"new_state": map[string]any{"entity_id": entityID, "state": now},
			},
		},
	})
}

func (f *fakeHA) PostedStates() []postedState {
	f.mu2.Lock()
	defer f.mu2.Unlock()
	out := make([]postedState, len(f.postedStates))
	copy(out, f.postedStates)
	return out
}

// recordingDoer captures invoked actions for assertion.
type recordingDoer struct {
	mu      sync.Mutex
	actions []power.Action
}

func (d *recordingDoer) Do(a power.Action) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.actions = append(d.actions, a)
	return nil
}

func (d *recordingDoer) Actions() []power.Action {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]power.Action, len(d.actions))
	copy(out, d.actions)
	return out
}

func TestBridge_ButtonPressTriggersAction(t *testing.T) {
	url, fake := newFakeHA(t)
	doer := &recordingDoer{}
	reader := sysinfo.New()
	cfg := &config.Config{
		HomeAssistantURL:  url,
		HostSlug:          "testhost",
		SensorIntervalSec: 60, // don't tick within the test window
	}

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg, "token", doer, reader) }()

	// Let ensureButtons + subscribe complete.
	time.Sleep(400 * time.Millisecond)

	fake.PressButton("input_button.windows_shutdown_testhost")

	if !waitFor(t, 2*time.Second, func() bool {
		for _, a := range doer.Actions() {
			if a == power.ActionShutdown {
				return true
			}
		}
		return false
	}) {
		t.Fatalf("bridge never dispatched shutdown action; got %+v", doer.Actions())
	}

	cancel()
	<-done
}

func TestBridge_InitialSensorPushHitsRest(t *testing.T) {
	url, fake := newFakeHA(t)
	cfg := &config.Config{
		HomeAssistantURL:  url,
		HostSlug:          "testhost",
		SensorIntervalSec: 60,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg, "token", &recordingDoer{}, sysinfo.New()) }()

	if !waitFor(t, 2*time.Second, func() bool {
		for _, p := range fake.PostedStates() {
			if strings.HasPrefix(p.EntityID, "sensor.windows_uptime_") {
				return true
			}
		}
		return false
	}) {
		t.Fatalf("bridge never posted any sensor; got %+v", fake.PostedStates())
	}

	cancel()
	<-done
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}
