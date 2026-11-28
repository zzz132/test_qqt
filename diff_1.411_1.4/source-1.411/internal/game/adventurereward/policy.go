// Package adventurereward owns adventure-only route and daily courage bonuses.
// Competitive experience and the combat/drop strength formula never use it.
package adventurereward

import (
	"math"
	"time"

	"qqtang/internal/game/activities"
)

type Route struct {
	ID                  uint32
	Name                string
	FirstMap, LastMap   uint32
	PermanentMultiplier float64
}

var routes = [...]Route{
	{12, "永冬之巅", 1649, 1650, 1},
	{6, "迷之沙漠", 1628, 1632, 2},
	{3, "机械王国", 1612, 1615, 3},
	{2, "魔法王国2", 1607, 1611, 2},
	{4, "黑龙王国", 1616, 1622, 2},
	{13, "迷失森林", 1800, 1804, 1.5},
}

func DailyRoutes() []Route { return append([]Route(nil), routes[:]...) }

func LookupRoute(id uint32) (Route, bool) {
	for _, route := range routes {
		if route.ID == id {
			return route, true
		}
	}
	return Route{}, false
}

func RouteForMap(mapID uint32) (Route, bool) {
	for _, route := range routes {
		if mapID >= route.FirstMap && mapID <= route.LastMap {
			return route, true
		}
	}
	// The three other timed routes use their actual activity IDs and map
	// ranges without entering the existing six-route daily selection pool.
	for _, route := range activities.AdventureRoutes() {
		if JourneyTimeThresholdMS(route.ID) != 0 && mapID >= route.FirstMap && mapID <= route.LastMap {
			return Route{route.ID, route.Name, route.FirstMap, route.LastMap, 1}, true
		}
	}
	return Route{}, false
}

// The game already resets its daily tasks in UTC+8. Use a fixed zone so an
// installed server does not require an external IANA timezone database.
var gameDayZone = time.FixedZone("Asia/Shanghai", 8*60*60)

func DayAt(now time.Time) (string, time.Time) {
	local := now.In(gameDayZone)
	next := time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, gameDayZone)
	return local.Format("2006-01-02"), next
}

// Policy is frozen when a party starts and survives stage changes/midnight.
type Policy struct {
	DayKey                string
	RouteID, DailyRouteID uint32
	PermanentMultiplier   float64
	DailyMultiplier       uint32
}

func ForMap(mapID, dailyRouteID uint32, dayKey string) Policy {
	policy := Policy{DayKey: dayKey, DailyRouteID: dailyRouteID, PermanentMultiplier: 1, DailyMultiplier: 1}
	if route, ok := RouteForMap(mapID); ok {
		policy.RouteID, policy.PermanentMultiplier = route.ID, route.PermanentMultiplier
		if _, dailyEligible := LookupRoute(route.ID); dailyEligible && dailyRouteID == route.ID {
			policy.DailyMultiplier = 2
		}
	}
	return policy
}

func (policy Policy) Multiplier() float64 {
	permanent, daily := policy.PermanentMultiplier, policy.DailyMultiplier
	if permanent == 0 {
		permanent = 1
	}
	if daily == 0 {
		daily = 1
	}
	return permanent * float64(daily)
}

// Zero retains the historical default. Reject nonfinite or negative values
// before they enter a durable ledger or an unsigned settlement packet.
func ValidMultiplier(multiplier float64) bool {
	return multiplier == 0 || (multiplier >= 1 && multiplier <= 6 && !math.IsNaN(multiplier) && !math.IsInf(multiplier, 0))
}

// Award is called only for positive courage growth. Penalties retain their
// original base, and uint32 settlement packets saturate instead of wrapping.
func Award(base uint32, multiplier float64) uint32 {
	return AwardWithTime(base, multiplier, 100)
}

// Round the whole reward once after map and time factors, identically for
// display and durable settlement. Current factors are integers or exact halves.
func AwardWithTime(base uint32, multiplier float64, timePercent uint32) uint32 {
	if multiplier == 0 {
		multiplier = 1
	}
	if !ValidMultiplier(multiplier) {
		return 0
	}
	value := float64(base) * multiplier * float64(timePercent) / 100
	if value > math.MaxUint32 {
		return math.MaxUint32
	}
	return uint32(value)
}
