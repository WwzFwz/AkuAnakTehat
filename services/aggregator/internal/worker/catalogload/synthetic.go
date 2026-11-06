package catalogload

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"time"
)

// region is an area with its own share of synthetic earthquakes. The weights mimic a
// natural catalog: most events sit on one subduction belt, which is the skew P1.2 asks for.
type region struct {
	name                 string
	latitude, longitude  float64
	latSpread, lonSpread float64
	weight               int
}

var regions = []region{
	{"Selatan Jawa", -9.0, 110.0, 1.0, 6.0, 60},
	{"Barat Sumatra", -1.5, 98.5, 3.0, 2.0, 20},
	{"Laut Banda", -6.5, 129.5, 1.5, 2.0, 10},
	{"Sulawesi Utara", 1.5, 125.0, 1.0, 1.0, 6},
	{"Papua", -3.0, 138.0, 1.5, 3.0, 4},
}

// Generate makes count synthetic catalog earthquakes with seed, ending at end.
// spikeRegion, when not empty, puts every event in that region within the last hour,
// to simulate a local swarm.
func Generate(count int, seed uint64, end time.Time, spikeRegion string) ([]Record, error) {
	random := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	prefix := "SYN"
	if spikeRegion != "" {
		prefix = "SPIKE"
	}
	raws := make([]json.RawMessage, count)
	for i := range raws {
		place, span := pick(random, spikeRegion)
		at := end.Add(-time.Duration(random.Int64N(int64(span))))
		raw, err := json.Marshal(syntheticEvent(random, place, at, fmt.Sprintf("%s-%d-%07d", prefix, seed, i)))
		if err != nil {
			return nil, err
		}
		raws[i] = raw
	}
	return recordsOf(raws)
}

func pick(random *rand.Rand, spikeRegion string) (region, time.Duration) {
	if spikeRegion != "" {
		for _, candidate := range regions {
			if candidate.name == spikeRegion {
				return candidate, time.Hour
			}
		}
	}
	roll := random.IntN(100)
	for _, candidate := range regions {
		if roll < candidate.weight {
			return candidate, 20 * 365 * 24 * time.Hour
		}
		roll -= candidate.weight
	}
	return regions[0], 20 * 365 * 24 * time.Hour
}

func syntheticEvent(random *rand.Rand, place region, at time.Time, id string) map[string]any {
	magnitude := 2.5 + random.ExpFloat64()*0.9
	return map[string]any{
		"event_id":          id,
		"magnitude":         round(min(magnitude, 9.5), 1),
		"depth_km":          round(5+random.Float64()*120, 1),
		"epicenter_lat":     round(place.latitude+(random.Float64()*2-1)*place.latSpread, 4),
		"epicenter_lon":     round(place.longitude+(random.Float64()*2-1)*place.lonSpread, 4),
		"region_name":       place.name,
		"occurred_at":       at.UTC().Truncate(time.Second).Format(time.RFC3339),
		"potential_tsunami": false,
		"catalog":           "synthetic",
	}
}

func round(value float64, digits int) float64 {
	scale := math.Pow(10, float64(digits))
	return math.Round(value*scale) / scale
}
