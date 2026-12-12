package fit

import (
	"math"
	"testing"
)

func TestDeviceName(t *testing.T) {
	nan := math.NaN()
	for _, c := range []struct {
		manuf, product float64
		name, want     string
	}{
		{115, nan, "iGPSPORT BSC300T", "iGPSPORT BSC300T"},
		{260, 0, "with {wo", "Zwift"},
		{nan, nan, "\x90\x8e\x8c\xb9\xf7\x7f", ""},
		{32, nan, "P\rq\xba", "Wahoo"},
	} {
		if got := deviceName(c.manuf, c.product, c.name); got != c.want {
			t.Errorf("deviceName(%v, %v, %q) = %q, want %q", c.manuf, c.product, c.name, got, c.want)
		}
	}
}
