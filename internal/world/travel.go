package world

import (
	"math"
	"time"
)

// Distance is the Euclidean distance between two waypoints.
func Distance(a, b Waypoint) float64 {
	return math.Hypot(float64(a.X-b.X), float64(a.Y-b.Y))
}

// Travel estimates the flight time and fuel for a trip of the given
// distance. It is an estimate only: the API's response is authoritative. A
// speed of zero or less is treated as 1.
func Travel(distance float64, speed int, mode string) (time.Duration, int) {
	if speed <= 0 {
		speed = 1
	}
	d := math.Round(math.Max(1, distance))
	m := 25.0
	fuel := int(d)
	switch mode {
	case "BURN":
		m, fuel = 12.5, 2*int(d)
	case "DRIFT":
		m, fuel = 250, 1
	case "STEALTH":
		m = 30
	}
	secs := math.Round(d*m/float64(speed) + 15)
	return time.Duration(secs) * time.Second, fuel
}
