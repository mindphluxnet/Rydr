package ingest

import (
	"time"

	"rydr/internal/track"
)

// DefaultName names an activity by sport and time of day, e.g. "Evening Ride"
// or "Radfahrt am Abend".
func DefaultName(lang, sport string, trainer bool, local time.Time) string {
	part := dayPart(local.Hour())
	kind := "activity"
	switch track.Family(sport) {
	case "ride":
		kind = "ride"
		if trainer {
			kind = "indoor"
		}
	case "run":
		kind = "run"
	case "walk":
		kind = "walk"
		if sport == "Hike" {
			kind = "hike"
		}
	}
	if lang == "de" {
		return deKinds[kind] + " " + deParts[part]
	}
	return enParts[part] + " " + enKinds[kind]
}

func dayPart(h int) int {
	switch {
	case h >= 5 && h < 11:
		return 0
	case h >= 11 && h < 14:
		return 1
	case h >= 14 && h < 18:
		return 2
	case h >= 18 && h < 22:
		return 3
	}
	return 4
}

var (
	enParts = []string{"Morning", "Lunch", "Afternoon", "Evening", "Night"}
	deParts = []string{"am Morgen", "am Mittag", "am Nachmittag", "am Abend", "in der Nacht"}
	enKinds = map[string]string{"ride": "Ride", "indoor": "Indoor Ride", "run": "Run", "walk": "Walk", "hike": "Hike", "activity": "Activity"}
	deKinds = map[string]string{"ride": "Radfahrt", "indoor": "Rollentraining", "run": "Lauf", "walk": "Spaziergang", "hike": "Wanderung", "activity": "Aktivität"}
)
