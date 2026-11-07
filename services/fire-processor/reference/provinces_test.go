package reference

import "testing"

func TestLoadReadsAllProvinces(t *testing.T) {
	table, err := Load()

	if err != nil || len(table.provinces) != 38 {
		t.Fatalf("provinces %d err %v", len(table.provinces), err)
	}
}

func TestNearestNamesProvinceOfPalangkaRaya(t *testing.T) {
	table, _ := Load()

	name := table.Nearest(-2.21, 113.92)

	if name != "Kalimantan Tengah" {
		t.Fatalf("name %q", name)
	}
}
