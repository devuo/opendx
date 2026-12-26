package views

import (
	"math"
	"strconv"
)

// movement contains the visual and spoken presentation of a Change.
type movement struct {
	Class, Arrow, Text, Label string
}

func moveOf(d float64, unit string) movement {
	if unit == "pts" {
		return describeChange(d, "Participation", unit, false)
	}
	return describeChange(d, "Experience Index", "", false)
}

func roundedChange(d float64, unit string) (float64, int) {
	if unit == "pts" {
		return math.Round(d), 0
	}
	return math.Round(d*10) / 10, 1
}

func describeChange(d float64, name, unit string, lowerIsBetter bool) movement {
	d, decimals := roundedChange(d, unit)
	suffix := ""
	if unit != "" {
		suffix = " " + unit
	}
	if d == 0 {
		return movement{"bg-slate-100 text-slate-600 ring-slate-500/10", "→", "0" + suffix, name + " unchanged since the comparison Snapshot"}
	}

	arrow, sign, direction := "↑", "+", "up"
	if d < 0 {
		arrow, sign, direction = "↓", "−", "down"
	}
	class := "bg-rose-50 text-rose-700 ring-rose-600/15"
	if (d > 0) != lowerIsBetter {
		class = "bg-emerald-50 text-emerald-700 ring-emerald-600/15"
	}
	text := sign + strconv.FormatFloat(math.Abs(d), 'f', decimals, 64) + suffix
	return movement{class, arrow, text, name + " " + direction + " " + text + " since the comparison Snapshot"}
}
