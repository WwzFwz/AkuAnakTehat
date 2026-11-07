package fire

import "math"

// Connectivity limits of the Definisi Kebakaran.
const (
	// LinkDistanceKM is the largest distance between two connected detections.
	LinkDistanceKM = 1.0
	// LinkMinutes is the largest time difference between two connected detections.
	LinkMinutes = 360
	// earthRadiusKM is the mean Earth radius (IUGG). The value is fixed because it
	// decides detections that sit right at the 1.0 km limit.
	earthRadiusKM = 6371.0088
	// cellDegrees is the grid size: 0.01 degree of latitude is about 1.11 km, so a
	// neighbour within 1 km is always in an adjacent cell.
	cellDegrees = 0.01
)

// Point is a position in degrees.
type Point struct{ Lat, Lon float64 }

// DistanceKM is the haversine distance between two points.
func DistanceKM(a, b Point) float64 {
	phi1, phi2 := radians(a.Lat), radians(b.Lat)
	dPhi, dLambda := radians(b.Lat-a.Lat), radians(b.Lon-a.Lon)
	h := math.Sin(dPhi/2)*math.Sin(dPhi/2) + math.Cos(phi1)*math.Cos(phi2)*math.Sin(dLambda/2)*math.Sin(dLambda/2)
	return 2 * earthRadiusKM * math.Asin(math.Min(1, math.Sqrt(h)))
}

func radians(degrees float64) float64 { return degrees * math.Pi / 180 }

// Linked applies both connectivity rules.
func Linked(a, b *Detection) bool {
	gap := a.Minute - b.Minute
	if gap < -LinkMinutes || gap > LinkMinutes {
		return false
	}
	return DistanceKM(Point{a.Latitude, a.Longitude}, Point{b.Latitude, b.Longitude}) <= LinkDistanceKM
}

type cell struct{ row, col int64 }

func cellOf(lat, lon float64) cell {
	return cell{row: int64(math.Floor(lat / cellDegrees)), col: int64(math.Floor(lon / cellDegrees))}
}

// neighbourCells lists the cells that may hold a point within 1 km. Longitude cells
// shrink towards the poles, so more columns are searched there.
func neighbourCells(lat, lon float64) []cell {
	center := cellOf(lat, lon)
	kmPerColumn := 111.195 * cellDegrees * math.Cos(radians(math.Min(math.Abs(lat)+cellDegrees, 89)))
	columns := int64(math.Ceil(LinkDistanceKM / kmPerColumn))
	cells := make([]cell, 0, 3*(2*columns+1))
	for row := center.row - 1; row <= center.row+1; row++ {
		for col := center.col - columns; col <= center.col+columns; col++ {
			cells = append(cells, cell{row: row, col: col})
		}
	}
	return cells
}

// grid indexes the included detections of open groups.
type grid map[cell][]*Detection

func (g grid) add(d *Detection) {
	c := cellOf(d.Latitude, d.Longitude)
	g[c] = append(g[c], d)
}

func (g grid) remove(d *Detection) {
	c := cellOf(d.Latitude, d.Longitude)
	list := g[c]
	for i, candidate := range list {
		if candidate == d {
			list[i] = list[len(list)-1]
			list = list[:len(list)-1]
			break
		}
	}
	if len(list) == 0 {
		delete(g, c)
		return
	}
	g[c] = list
}

// linkedTo returns the indexed detections connected to d, excluding d itself.
func (g grid) linkedTo(d *Detection) []*Detection {
	var linked []*Detection
	for _, c := range neighbourCells(d.Latitude, d.Longitude) {
		for _, candidate := range g[c] {
			if candidate != d && Linked(d, candidate) {
				linked = append(linked, candidate)
			}
		}
	}
	return linked
}
