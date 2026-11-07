package hazard

import "testing"

func TestTypeOfPairsEverySourceWithOneType(t *testing.T) {
	want := map[string]string{"BMKG": "SEISMIC", "PVMBG": "VOLCANIC", "SATELIT": "WILDFIRE", "SENSOR_PANTAI": "COASTAL"}
	for source, hazardType := range want {
		got := TypeOf(source)

		if got != hazardType || SourceOf(hazardType) != source {
			t.Errorf("source %s maps to %q and back to %q", source, got, SourceOf(hazardType))
		}
	}
}

func TestUnknownValuesAreRejected(t *testing.T) {
	if IsSource("FIELD_REPORT") || IsType("TSUNAMI") || IsSeverity("Siaga") {
		t.Fatal("unknown value accepted")
	}
}
