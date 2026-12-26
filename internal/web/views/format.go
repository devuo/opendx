package views

import (
	"fmt"
	"strings"
	"time"

	"github.com/devuo/opendx/internal/results"
)

// UnderHalfParticipation is the Participation, in percent, below which a
// Participation bar turns amber and says so.
const UnderHalfParticipation = 50

// ShortDate formats a calendar day the way every page writes dates.
func ShortDate(t time.Time) string { return t.UTC().Format("2 Jan 2006") }

func dayMonth(t time.Time) string { return t.UTC().Format("2 Jan") }

// JoinNames lists names in a sentence, shortening long lists.
func JoinNames(names []string) string {
	switch n := len(names); {
	case n == 0:
		return ""
	case n == 1:
		return names[0]
	case n <= 3:
		return strings.Join(names[:n-1], ", ") + " and " + names[n-1]
	default:
		return strings.Join(names[:2], ", ") + fmt.Sprintf(" and %d others", n-2)
	}
}

func initials(name string) string {
	var out []rune
	for _, part := range strings.Fields(name) {
		out = append(out, []rune(part)[0])
		if len(out) == 2 {
			break
		}
	}
	return strings.ToUpper(string(out))
}

func ago(now, at time.Time) string {
	days := int(now.UTC().Truncate(24*time.Hour).Sub(at.UTC().Truncate(24*time.Hour)).Hours() / 24)
	switch {
	case days < -1:
		return fmt.Sprintf("in %d days", -days)
	case days == -1:
		return "tomorrow"
	case days == 0:
		if d := now.Sub(at); d >= 0 && d < time.Hour {
			return "just now"
		} else if d >= 0 {
			return fmt.Sprintf("%dh ago", int(d.Hours()))
		}
		return "today"
	case days == 1:
		return "yesterday"
	case days < 14:
		return fmt.Sprintf("%d days ago", days)
	case days < 60:
		return fmt.Sprintf("%d weeks ago", days/7)
	}
	return fmt.Sprintf("%d months ago", days/30)
}

func activityWhen(now, at time.Time) string {
	days := int(now.UTC().Truncate(24*time.Hour).Sub(at.UTC().Truncate(24*time.Hour)).Hours() / 24)
	if days > 6 || days < -6 {
		return dayMonth(at)
	}
	return ago(now, at)
}

func share(done, total int) int {
	if total == 0 {
		return 0
	}
	return 100 * done / total
}

func widthStyle(pct int) string { return fmt.Sprintf("width: %d%%", max(0, min(100, pct))) }

func percent(value float64) string {
	return fmt.Sprintf("%.1f%%", value)
}

func indexValue(v *float64) string {
	if v == nil {
		return "—"
	}
	return fmt.Sprintf("%.0f", *v)
}

func participationValue(r results.ResponseRate) string {
	if !r.Known() {
		return "—"
	}
	return fmt.Sprintf("%d%%", r.Percent())
}
