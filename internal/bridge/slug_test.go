package bridge

import "testing"

func TestHostSlug_neverEmpty(t *testing.T) {
	got := hostSlug()
	if got == "" {
		t.Fatal("hostSlug() returned empty")
	}
	for _, r := range got {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= '0' && r <= '9':
		case r == '_':
		default:
			t.Fatalf("hostSlug() contains invalid rune %q in %q", r, got)
		}
	}
}

func TestButtonEntities_coverAllActions(t *testing.T) {
	btns := buttonEntities("host")
	if len(btns) == 0 {
		t.Fatal("no buttons defined")
	}
	for _, b := range btns {
		if b.EntityID == "" || b.Name == "" {
			t.Fatalf("incomplete button: %+v", b)
		}
		if !startsWith(b.EntityID, "input_button.") {
			t.Fatalf("entity_id should be input_button.*: %s", b.EntityID)
		}
	}
}

func TestSensorEntities_namesPrefixed(t *testing.T) {
	for _, s := range sensorEntities("host") {
		if !startsWith(s.EntityID, "sensor.windows_") {
			t.Fatalf("entity_id should be sensor.windows_*: %s", s.EntityID)
		}
	}
}

func startsWith(s, prefix string) bool {
	return len(s) >= len(prefix) && s[:len(prefix)] == prefix
}
