package activities

import "time"

// WeekendQuantities overlays the existing weekday total. An explicit zero
// disables this drop on that day, while an omitted field inherits the base.
type WeekendQuantities struct {
	SaturdayQuantity *uint32 `json:"saturday_quantity,omitempty"`
	SundayQuantity   *uint32 `json:"sunday_quantity,omitempty"`
}

const maxDropQuantity = 32

func (q WeekendQuantities) totals(base uint32) [3]uint32 {
	quantities := [3]uint32{base, base, base}
	if q.SaturdayQuantity != nil {
		quantities[1] = *q.SaturdayQuantity
	}
	if q.SundayQuantity != nil {
		quantities[2] = *q.SundayQuantity
	}
	return quantities
}

func (q WeekendQuantities) valid(base uint32) bool {
	for _, quantity := range q.totals(base) {
		if quantity > maxDropQuantity {
			return false
		}
	}
	return true
}

func (d DropRule) QuantityAt(at time.Time) uint32 {
	switch at.In(Beijing).Weekday() {
	case time.Saturday:
		if d.SaturdayQuantity != nil {
			return *d.SaturdayQuantity
		}
	case time.Sunday:
		if d.SundayQuantity != nil {
			return *d.SundayQuantity
		}
	}
	return d.Quantity
}
