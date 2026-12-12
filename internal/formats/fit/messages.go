package fit

import (
	"errors"
	"fmt"
	"math"
	"unicode"
	"unicode/utf8"

	"rydr/internal/track"
)

const semicircle = 180.0 / (1 << 31)

func (d *decoder) handle(m *message) {
	a := d.act
	switch m.num {
	case msgFileID:
		d.manuf, d.product = m.get(1), m.get(2)
		if s := m.strs[8]; s != "" {
			d.prodName = s
		}
	case msgSport:
		if math.IsNaN(d.sport) {
			d.sport, d.subSport = m.get(0), m.get(1)
		}
	case msgRecord:
		ts := m.get(253)
		if math.IsNaN(ts) {
			return
		}
		s := track.NewSample(fitTime(ts))
		if lat, lon := m.get(0), m.get(1); !math.IsNaN(lat) && !math.IsNaN(lon) {
			s.Lat, s.Lon = lat*semicircle, lon*semicircle
		}
		if v := m.get(78); !math.IsNaN(v) {
			s.Alt = v/5 - 500
		} else if v := m.get(2); !math.IsNaN(v) {
			s.Alt = v/5 - 500
		}
		if v := m.get(5); !math.IsNaN(v) {
			s.Dist = v / 100
		}
		if v := m.get(73); !math.IsNaN(v) {
			s.Speed = v / 1000
		} else if v := m.get(6); !math.IsNaN(v) {
			s.Speed = v / 1000
		}
		s.HR, s.Cad, s.Power, s.Temp = m.get(3), m.get(4), m.get(7), m.get(13)
		a.Samples = append(a.Samples, s)
	case msgLap:
		l := track.Lap{Elapsed: m.get(7) / 1000, Timer: m.get(8) / 1000, Distance: m.get(9) / 100}
		if v := m.get(2); !math.IsNaN(v) {
			l.Start = fitTime(v)
		}
		a.Laps = append(a.Laps, l)
	case msgSession:
		d.sessions++
		if d.sessions == 1 {
			if v := m.get(2); !math.IsNaN(v) {
				a.Start = fitTime(v)
			}
			if v := m.get(5); !math.IsNaN(v) {
				d.sport, d.subSport = v, m.get(6)
			}
		}
		t := &a.Totals
		add(&t.Elapsed, m.get(7)/1000)
		add(&t.Timer, m.get(8)/1000)
		add(&t.Distance, m.get(9)/100)
		add(&t.Calories, m.get(11))
		add(&t.Ascent, m.get(22))
		add(&t.Descent, m.get(23))
	case msgActivity:
		ts, local := m.get(253), m.get(5)
		if !math.IsNaN(ts) && !math.IsNaN(local) {
			off := int(math.Round((local-ts)/900)) * 900 // whole quarter hours
			if off >= -14*3600 && off <= 14*3600 {
				a.UTCOffset = &off
			}
		}
	}
}

// add sums device totals across sessions; NaN stays NaN only if every part is missing.
func add(dst *float64, v float64) {
	if math.IsNaN(v) {
		return
	}
	if math.IsNaN(*dst) {
		*dst = 0
	}
	*dst += v
}

func (d *decoder) finish() (*track.Activity, error) {
	a := d.act
	if len(a.Samples) == 0 && math.IsNaN(a.Totals.Elapsed) {
		return nil, errors.New("fit: no activity data in file")
	}
	a.Sport, a.Trainer = sportType(d.sport, d.subSport)
	a.Device = deviceName(d.manuf, d.product, d.prodName)
	a.Normalize()
	return a, nil
}

// sportType maps FIT sport/sub_sport to a Strava sport_type and the trainer flag.
func sportType(sport, sub float64) (string, bool) {
	switch int(sport) {
	case 1: // running
		switch int(sub) {
		case 1: // treadmill
			return "Run", true
		case 3:
			return "TrailRun", false
		case 58:
			return "VirtualRun", true
		}
		return "Run", false
	case 2: // cycling
		switch int(sub) {
		case 6, 5: // indoor_cycling, spin
			return "Ride", true
		case 58: // virtual_activity
			return "VirtualRide", true
		case 8, 9: // mountain, downhill
			return "MountainBikeRide", false
		case 46:
			return "GravelRide", false
		case 28:
			return "EBikeRide", false
		case 47:
			return "EMountainBikeRide", false
		}
		return "Ride", false
	case 21: // e_biking
		return "EBikeRide", false
	case 11:
		return "Walk", false
	case 17:
		return "Hike", false
	case 5:
		return "Swim", false
	case 15:
		return "Rowing", false
	case 12:
		return "NordicSki", false
	case 13:
		return "AlpineSki", false
	case 4: // fitness_equipment
		switch int(sub) {
		case 14:
			return "Rowing", true
		case 15:
			return "Elliptical", true
		}
		return "Workout", true
	}
	return "Workout", false
}

var manufacturers = map[int]string{
	1: "Garmin", 23: "Suunto", 32: "Wahoo", 260: "Zwift", 265: "Strava", 289: "Hammerhead", 294: "COROS", 115: "iGPSPORT",
}

// products names models whose files carry no product name.
var products = map[[2]int]string{{115, 302}: "iGPSPORT BSC300T"}

func deviceName(manuf, product float64, name string) string {
	// Zwift fills product_name with uninitialised memory; elsewhere a name is
	// taken only if it is clean text.
	if name != "" && manuf != 260 && cleanName(name) {
		return name
	}
	if manuf == 260 {
		return "Zwift"
	}
	if math.IsNaN(manuf) {
		return ""
	}
	if p, ok := products[[2]int{int(manuf), int(product)}]; ok {
		return p
	}
	m, ok := manufacturers[int(manuf)]
	if !ok {
		m = fmt.Sprintf("Manufacturer %d", int(manuf))
	}
	if math.IsNaN(product) {
		return m
	}
	return fmt.Sprintf("%s (%d)", m, int(product))
}

// cleanName reports whether a device name is printable UTF-8 text.
func cleanName(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}
