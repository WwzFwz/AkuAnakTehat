package analytics

import "time"

func addSeries(series []Series, counts []Count) []Series {
	for _, count := range counts {
		index := seriesIndex(series, count.HazardType)
		if index < 0 {
			series = append(series, Series{HazardType: count.HazardType})
			index = len(series) - 1
		}
		series[index].Points = addPoint(series[index].Points, count.Start, count.N)
	}
	return series
}

func seriesIndex(series []Series, hazardType string) int {
	for i, entry := range series {
		if entry.HazardType == hazardType {
			return i
		}
	}
	return -1
}

func addPoint(points []Point, start time.Time, n int) []Point {
	for i := range points {
		if points[i].Start.Equal(start) {
			points[i].Count += n
			return points
		}
	}
	return append(points, Point{Start: start.UTC(), Count: n})
}

func addSeverity(rows []SeverityCount, counts []Count) []SeverityCount {
	for _, count := range counts {
		found := false
		for i := range rows {
			if rows[i].HazardType == count.HazardType && rows[i].Severity == count.Severity {
				rows[i].Count += count.N
				found = true
				break
			}
		}
		if !found {
			rows = append(rows, SeverityCount{HazardType: count.HazardType, Severity: count.Severity, Count: count.N})
		}
	}
	return rows
}

func addAreas(rows []AreaCount, counts []Count) []AreaCount {
	for _, count := range counts {
		found := false
		for i := range rows {
			if rows[i].Area == count.Area && rows[i].HazardType == count.HazardType {
				rows[i].Count += count.N
				found = true
				break
			}
		}
		if !found {
			rows = append(rows, AreaCount{Area: count.Area, HazardType: count.HazardType, Count: count.N})
		}
	}
	return rows
}
