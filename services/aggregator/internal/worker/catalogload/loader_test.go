package catalogload

import (
	"strings"
	"testing"
	"time"
)

func TestReadCSVMapsColumnsToBMKGFields(t *testing.T) {
	csv := "id,mag,depth,lat,lon,place,time\nC1,5.4,33,-8.1,110.3,Selatan Jawa,1998-04-02T11:20:00Z\n"
	columns := map[string]string{"event_id": "id", "magnitude": "mag", "depth_km": "depth", "epicenter_lat": "lat",
		"epicenter_lon": "lon", "region_name": "place", "occurred_at": "time"}

	records, err := Read(strings.NewReader(csv), "csv", columns)

	if err != nil || len(records) != 1 || !strings.Contains(string(records[0].Payload), `"magnitude":5.4`) {
		t.Fatalf("err %v records %+v", err, records)
	}
}

func TestSameCatalogGivesSameMessageIDs(t *testing.T) {
	line := `{"event_id":"C1","magnitude":5}` + "\n"

	first, _ := Read(strings.NewReader(line), "jsonl", nil)
	second, _ := Read(strings.NewReader(line), "jsonl", nil)

	if first[0].MessageID != second[0].MessageID || first[0].HazardID == "" {
		t.Fatalf("ids %q %q", first[0].MessageID, second[0].MessageID)
	}
}

func TestGeneratedCatalogIsSkewedTowardOneBelt(t *testing.T) {
	records, err := Generate(2000, 7, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), "")

	java := 0
	for _, record := range records {
		if strings.Contains(string(record.Payload), "Selatan Jawa") {
			java++
		}
	}
	if err != nil || java < 1000 {
		t.Fatalf("err %v, only %d of 2000 in the main belt", err, java)
	}
}
