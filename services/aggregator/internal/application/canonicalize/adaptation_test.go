package canonicalize

import (
	"strings"
	"testing"
)

func TestRenameAdaptationRecoversRenamedField(t *testing.T) {
	adaptations, err := ParseAdaptations("rename:pvmbg.volcanic-reports:level:alert_level")
	body := `[` + strings.Replace(volcanicRecord, `"alert_level"`, `"level"`, 1) + `]`

	items, _ := Decode(VolcanicEndpoint, []byte(body), adaptations)

	if err != nil || items[0].Err != nil || items[0].Volcanic.Alert != "Siaga" {
		t.Fatalf("err %v item %+v", err, items[0])
	}
}

func TestLevelNumberAdaptationReadsNumericLevel(t *testing.T) {
	adaptations, _ := ParseAdaptations("level_number:pvmbg.volcanic-reports:alert_level")
	body := `[` + strings.Replace(volcanicRecord, `"alert_level":"Siaga"`, `"alert_level":4`, 1) + `]`

	items, _ := Decode(VolcanicEndpoint, []byte(body), adaptations)

	if items[0].Err != nil || items[0].Volcanic.Alert != "Awas" {
		t.Fatalf("item %+v", items[0])
	}
}

func TestInvalidAdaptationIsRejectedAtStart(t *testing.T) {
	if _, err := ParseAdaptations("rename:unknown.endpoint:a:b"); err == nil {
		t.Fatal("unknown endpoint accepted")
	}
}
