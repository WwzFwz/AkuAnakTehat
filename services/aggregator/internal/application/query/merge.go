package query

import (
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
	"sort"
)

// MergeNewest combines unit pages into one list ordered by occurred_at, then hazard_id,
// both descending, and keeps at most limit events. Each unit already applied the same
// filter and cursor, so the first limit events of the union are the correct page.
func MergeNewest(pages []UnitPage, limit int) []hazard.Event {
	var all []hazard.Event
	for _, page := range pages {
		if page.Err == nil {
			all = append(all, page.Events...)
		}
	}
	sort.Slice(all, func(i, j int) bool { return newer(all[i], all[j]) })
	if len(all) > limit {
		all = all[:limit]
	}
	return all
}

func newer(a, b hazard.Event) bool {
	if !a.OccurredAt.Equal(b.OccurredAt) {
		return a.OccurredAt.After(b.OccurredAt)
	}
	return a.ID > b.ID
}

// UnavailableUnits names the units whose page failed, in unit order.
func UnavailableUnits(pages []UnitPage) []string {
	units := []string{}
	for _, page := range pages {
		if page.Err != nil {
			units = append(units, page.Unit)
		}
	}
	return units
}
