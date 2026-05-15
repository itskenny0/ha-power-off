// Package bridge connects HA's WebSocket to local power actions and pushes
// system sensor readings back to HA via the REST API.
//
// One Run() call is one full session: ensure the button/sensor entities
// exist, subscribe to state_changed for our buttons, start the sensor
// poller, and forward events both directions until ctx cancellation or a
// hard error. The caller wraps this in a reconnect loop.
package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"ha-power/internal/config"
	"ha-power/internal/haclient"
	"ha-power/internal/logx"
	"ha-power/internal/power"
	"ha-power/internal/sysinfo"
)

// Run blocks until ctx is done or an unrecoverable error. Returns nil on
// graceful shutdown via ctx.
func Run(ctx context.Context, cfg *config.Config, accessToken string, doer power.Doer, reader sysinfo.Reader) error {
	if cfg.HomeAssistantURL == "" {
		return errors.New("bridge: not configured")
	}
	if cfg.HostSlug == "" {
		cfg.HostSlug = hostSlug()
	}
	slug := cfg.HostSlug

	logx.Infof("bridge: connecting to %s", cfg.HomeAssistantURL)
	ws, err := haclient.Dial(ctx, cfg.HomeAssistantURL, accessToken)
	if err != nil {
		return fmt.Errorf("dial: %w", err)
	}
	defer ws.Close()

	buttons := buttonEntities(slug)
	sensors := sensorEntities(slug)

	if err := ensureButtons(ctx, ws, buttons); err != nil {
		return fmt.Errorf("ensure buttons: %w", err)
	}

	events, unsub, err := ws.Subscribe(ctx, map[string]any{
		"type":       "subscribe_events",
		"event_type": "state_changed",
	})
	if err != nil {
		return fmt.Errorf("subscribe: %w", err)
	}
	defer unsub()

	// First sensor push immediately so HA's history graph has a starting
	// point right after a reconnect.
	pushSensors(ctx, cfg.HomeAssistantURL, accessToken, sensors, reader)

	interval := time.Duration(cfg.SensorIntervalSec) * time.Second
	if interval < time.Second {
		interval = 15 * time.Second
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()

	// Index button entity_id → Action for fast event dispatch.
	byID := make(map[string]power.Action, len(buttons))
	for _, b := range buttons {
		byID[b.EntityID] = b.Action
	}

	logx.Infof("bridge: ready (%d buttons, %d sensors, slug=%s)", len(buttons), len(sensors), slug)

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			pushSensors(ctx, cfg.HomeAssistantURL, accessToken, sensors, reader)
		case raw, ok := <-events:
			if !ok {
				return errors.New("ws closed")
			}
			handleButtonEvent(raw, byID, doer)
		}
	}
}

// ---- buttons ---------------------------------------------------------------

type buttonDef struct {
	Action   power.Action
	EntityID string // input_button.windows_<action>_<slug>
	Name     string // slug used as `name:` when creating the helper
	Icon     string
}

func buttonEntities(slug string) []buttonDef {
	out := make([]buttonDef, 0, len(power.AllActions()))
	for _, a := range power.AllActions() {
		name := fmt.Sprintf("windows_%s_%s", string(a), slug)
		out = append(out, buttonDef{
			Action:   a,
			EntityID: "input_button." + name,
			Name:     name,
			Icon:     a.Icon(),
		})
	}
	return out
}

func ensureButtons(ctx context.Context, ws *haclient.WS, btns []buttonDef) error {
	for _, b := range btns {
		s, err := ws.GetState(ctx, b.EntityID)
		if err != nil {
			return err
		}
		if s != nil {
			continue
		}
		_, err = ws.Call(ctx, map[string]any{
			"type": "input_button/create",
			"name": b.Name,
			"icon": b.Icon,
		})
		if err != nil {
			return fmt.Errorf("input_button/create %s: %w", b.Name, err)
		}
		logx.Infof("created entity %s", b.EntityID)
	}
	return nil
}

func handleButtonEvent(raw json.RawMessage, byID map[string]power.Action, doer power.Doer) {
	var ev struct {
		Event struct {
			Data haclient.StateChangedData `json:"data"`
		} `json:"event"`
	}
	if err := json.Unmarshal(raw, &ev); err != nil {
		return
	}
	d := ev.Event.Data
	if d.NewState == nil || d.OldState == nil {
		// Entity created (no old_state) or removed (no new_state). The
		// creation case fires "unknown" → "unknown" which we want to
		// ignore; only treat actual presses (old != new timestamp) as
		// triggers. A user pressing the button always changes the
		// timestamp, so old_state being non-nil with a different value is
		// the right gate.
		return
	}
	if d.OldState.State == d.NewState.State {
		return
	}
	action, ok := byID[d.EntityID]
	if !ok {
		return
	}
	logx.Infof("bridge: %s pressed → %s", d.EntityID, action)
	if err := doer.Do(action); err != nil {
		logx.Warnf("bridge: action %s failed: %v", action, err)
	}
}

// ---- sensors ---------------------------------------------------------------

type sensorDef struct {
	EntityID    string
	Friendly    string
	Unit        string // "" if none
	DeviceClass string // "" if none
	StateClass  string // "measurement" for gauge-like values, else ""
	Icon        string
	// Render converts a Reading into a state string + extra attributes.
	// Returning ("", nil) means "skip this sample" (e.g. idle in service mode).
	Render func(sysinfo.Reading) (string, map[string]any)
}

func sensorEntities(slug string) []sensorDef {
	pct := func(get func(sysinfo.Reading) float64) func(sysinfo.Reading) (string, map[string]any) {
		return func(r sysinfo.Reading) (string, map[string]any) {
			return fmt.Sprintf("%.1f", get(r)), nil
		}
	}
	return []sensorDef{
		{
			EntityID: "sensor.windows_uptime_" + slug, Friendly: "Windows uptime",
			Unit: "s", DeviceClass: "duration", StateClass: "measurement",
			Icon: "mdi:timer-outline",
			Render: func(r sysinfo.Reading) (string, map[string]any) {
				return fmt.Sprintf("%d", r.UptimeSeconds), nil
			},
		},
		{
			EntityID: "sensor.windows_last_boot_" + slug, Friendly: "Windows last boot",
			DeviceClass: "timestamp", Icon: "mdi:clock-start",
			Render: func(r sysinfo.Reading) (string, map[string]any) {
				return r.LastBootTime.UTC().Format(time.RFC3339), nil
			},
		},
		{
			EntityID: "sensor.windows_user_" + slug, Friendly: "Windows logged-in user",
			Icon: "mdi:account",
			Render: func(r sysinfo.Reading) (string, map[string]any) {
				if r.LoggedInUser == "" {
					return "unknown", nil
				}
				return r.LoggedInUser, nil
			},
		},
		{
			EntityID: "sensor.windows_idle_" + slug, Friendly: "Windows idle",
			Unit: "s", DeviceClass: "duration", StateClass: "measurement",
			Icon: "mdi:account-clock",
			Render: func(r sysinfo.Reading) (string, map[string]any) {
				if r.IdleSeconds < 0 {
					return "", nil // skip — unknowable from session 0
				}
				return fmt.Sprintf("%d", r.IdleSeconds), nil
			},
		},
		{
			EntityID: "sensor.windows_cpu_" + slug, Friendly: "Windows CPU",
			Unit: "%", StateClass: "measurement", Icon: "mdi:cpu-64-bit",
			Render: pct(func(r sysinfo.Reading) float64 { return r.CPUPercent }),
		},
		{
			EntityID: "sensor.windows_memory_" + slug, Friendly: "Windows memory",
			Unit: "%", StateClass: "measurement", Icon: "mdi:memory",
			Render: pct(func(r sysinfo.Reading) float64 { return r.MemoryPercent }),
		},
		{
			EntityID: "sensor.windows_disk_" + slug, Friendly: "Windows disk",
			Unit: "%", StateClass: "measurement", Icon: "mdi:harddisk",
			Render: pct(func(r sysinfo.Reading) float64 { return r.DiskPercent }),
		},
	}
}

func pushSensors(ctx context.Context, hassURL, token string, sensors []sensorDef, reader sysinfo.Reader) {
	r := reader.Read()
	for _, s := range sensors {
		state, attrs := s.Render(r)
		if state == "" {
			continue
		}
		if err := postState(ctx, hassURL, token, s, state, attrs); err != nil {
			logx.Warnf("push %s: %v", s.EntityID, err)
		}
	}
}

// postState POSTs a single sensor reading to HA's REST API. We use REST
// rather than the WS API because there's no WS message that sets an
// arbitrary entity's state — input_number/set_value et al. only apply to
// helpers, and sensors aren't helpers. POST /api/states/<entity_id> both
// creates and updates the entity.
func postState(ctx context.Context, hassURL, token string, s sensorDef, state string, extra map[string]any) error {
	attrs := map[string]any{
		"friendly_name": s.Friendly,
	}
	if s.Unit != "" {
		attrs["unit_of_measurement"] = s.Unit
	}
	if s.DeviceClass != "" {
		attrs["device_class"] = s.DeviceClass
	}
	if s.StateClass != "" {
		attrs["state_class"] = s.StateClass
	}
	if s.Icon != "" {
		attrs["icon"] = s.Icon
	}
	for k, v := range extra {
		attrs[k] = v
	}

	body, err := json.Marshal(map[string]any{
		"state":      state,
		"attributes": attrs,
	})
	if err != nil {
		return err
	}
	url := strings.TrimRight(hassURL, "/") + "/api/states/" + s.EntityID
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

var httpClient = &http.Client{Timeout: 15 * time.Second}

// hostSlug returns a slugified hostname suitable for an HA entity_id suffix.
func hostSlug() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "pc"
	}
	var b strings.Builder
	for _, r := range strings.ToLower(h) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if b.Len() > 0 && b.String()[b.Len()-1] != '_' {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		out = "pc"
	}
	return out
}
