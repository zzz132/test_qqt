package probe

import "math"

// applyExperienceMultiplier reads the competitive-only GM setting. Adventure
// courage uses its own additive setting and route policy, never this multiplier.
func (server *Server) applyExperienceMultiplier(points uint32) uint32 {
	return scaleExperience(points, server.currentExperienceMultiplier())
}

func scaleExperience(points uint32, multiplier float64) uint32 {
	if points == 0 {
		return points
	}
	hundredths := uint64(math.Round(multiplier * 100))
	if hundredths == 100 {
		return points
	}
	scaled := uint64(points) * hundredths / 100
	if scaled > math.MaxUint32 {
		return math.MaxUint32
	}
	return uint32(scaled)
}

func (server *Server) currentExperienceMultiplier() float64 {
	if server == nil || server.config.GMSettings == nil {
		return 1
	}
	return server.config.GMSettings.Snapshot().ExperienceMultiplier
}
