// Package reference holds the static province table of BNPB used for area_name.
// The points are approximate centres of the 38 provinces, written by the team in the
// same way the M1 volcano table was; they are not an official boundary dataset.
package reference

import (
	_ "embed"
	"encoding/csv"
	"fmt"
	"strconv"
	"strings"

	"example.com/akuanaktehat/fire-processor/internal/fire"
)

//go:embed provinces.csv
var provincesCSV string

// Province is one row of the table.
type Province struct {
	Name      string
	Latitude  float64
	Longitude float64
}

// Table finds the province whose centre is nearest to a point.
type Table struct{ provinces []Province }

// Load parses the embedded table.
func Load() (*Table, error) {
	rows, err := csv.NewReader(strings.NewReader(provincesCSV)).ReadAll()
	if err != nil {
		return nil, err
	}
	table := &Table{}
	for _, row := range rows[1:] {
		lat, latErr := strconv.ParseFloat(row[1], 64)
		lon, lonErr := strconv.ParseFloat(row[2], 64)
		if latErr != nil || lonErr != nil {
			return nil, fmt.Errorf("province %q has invalid coordinates", row[0])
		}
		table.provinces = append(table.provinces, Province{Name: row[0], Latitude: lat, Longitude: lon})
	}
	return table, nil
}

// Nearest returns the province with the closest centre by haversine distance; on a
// tie the earlier row wins, so the answer is stable.
func (t *Table) Nearest(lat, lon float64) string {
	best, bestKM := "", 0.0
	for _, p := range t.provinces {
		km := fire.DistanceKM(fire.Point{Lat: lat, Lon: lon}, fire.Point{Lat: p.Latitude, Lon: p.Longitude})
		if best == "" || km < bestKM {
			best, bestKM = p.Name, km
		}
	}
	return best
}
