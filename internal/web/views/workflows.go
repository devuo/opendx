package views

import (
	"strconv"
)

// Recommended number of Workflows in a Snapshot.
const (
	minRecommendedWorkflows = 8
	maxRecommendedWorkflows = 12
)

// number formats a Workflow value with at most one decimal place.
func number(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// rounded formats a Workflow aggregate to one decimal place, dropping a
// trailing ".0".
func rounded(v float64) string {
	s := strconv.FormatFloat(v, 'f', 1, 64)
	if len(s) > 2 && s[len(s)-2:] == ".0" {
		s = s[:len(s)-2]
	}
	if s == "-0" {
		s = "0"
	}
	return s
}

// optimalRange describes a Workflow's Optimal range in its unit.
func optimalRange(min, max *float64, unit string) string {
	switch {
	case min != nil && max != nil:
		return number(*min) + " to " + number(*max) + " " + unit
	case max != nil:
		return number(*max) + " " + unit + " or less"
	case min != nil:
		return number(*min) + " " + unit + " or more"
	}
	return "None"
}

func betterDirection(lowerIsBetter bool) string {
	if lowerIsBetter {
		return "Lower is better"
	}
	return "Higher is better"
}

func optionalNumber(v *float64) string {
	if v == nil {
		return ""
	}
	return number(*v)
}
