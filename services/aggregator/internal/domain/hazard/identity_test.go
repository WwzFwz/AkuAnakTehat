package hazard

import "testing"

func TestNewHazardIDMatchesContractExamples(t *testing.T) {
	cases := []struct{ source, ref, want string }{
		{"BMKG", "DEMO-E001", "e8d1426d-ef8c-584d-b474-9de17e748810"},
		{"SATELIT", "fire-0a41c7", "3d6579af-1817-554e-9074-8530f89a72e2"},
		{"SENSOR_PANTAI", "buoy-01|2026-11-14T00:00:00Z", "37e12ab2-9343-5719-af7d-6e21e8043fcb"},
	}
	for _, c := range cases {
		got := NewHazardID(c.source, c.ref)

		if got != c.want {
			t.Errorf("NewHazardID(%q, %q) = %s, want %s", c.source, c.ref, got, c.want)
		}
	}
}

func TestNewHazardIDSeparatesSources(t *testing.T) {
	first := NewHazardID("BMKG", "X1")

	second := NewHazardID("PVMBG", "X1")

	if first == second {
		t.Fatal("different sources produced the same hazard_id")
	}
}
