package mapdata

import "slices"

// CompetitiveBossCatalog returns all supported encounter kinds, independent of
// map selection, as sorted defensive copies for GM configuration.
func CompetitiveBossCatalog() []CompetitiveBossCandidate {
	ids := make([]string, 0, len(competitiveBossesByID))
	for id := range competitiveBossesByID {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	out := make([]CompetitiveBossCandidate, 0, len(ids))
	for _, id := range ids {
		out = append(out, cloneCompetitiveBossCandidate(competitiveBossesByID[id]))
	}
	return out
}
