package views

import (
	"fmt"
	"net/url"
	"strings"
	"unicode"

	"github.com/devuo/opendx/internal/results"
)

// DriverPlan contains only the selected Driver's published baseline.
// Filter is used for navigation. Its value must not appear in the file.
type DriverPlan struct {
	Filter string
	Score  *results.PublishedScore
}

func (p DriverPlan) Scope() string {
	switch {
	case p.Filter == "":
		return "Organization"
	case strings.HasPrefix(p.Filter, "team:"):
		return "Selected Team"
	default:
		return "Selected Attribute"
	}
}

func (p DriverPlan) Baseline() string {
	if p.Score == nil {
		return "Hidden"
	}
	return fmt.Sprintf("%s · %d applicable ratings", percent(p.Score.Value), p.Score.SampleSize)
}

func (p DriverPlan) Path(path string, download bool) string {
	q := url.Values{}
	if p.Filter != "" {
		q.Set("filter", p.Filter)
	}
	if download {
		q.Set("format", "markdown")
	}
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

// Driver names are Admin-editable. Keep them on one line and exclude
// Markdown punctuation, HTML, URLs, mentions and invisible controls.
func planDriverName(name string) string {
	text := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || r == '-' {
			return r
		}
		return ' '
	}, name)
	if s := strings.Join(strings.Fields(text), " "); s != "" {
		return s
	}
	return "Driver"
}

func (p DriverPlan) Markdown(snapshot results.Snapshot, name string) string {
	return fmt.Sprintf(`# Action plan — %s

- Snapshot — %s
- Scope — %s
- Driver score — %s

## Commitment

- Change to try — [one concrete action]
- Accountable role — [role]
- Delivery — [date and completion check]
- Indicator — [measure, unit and desired change]

## Next review

- Review date — [after the next Snapshot closes]
- Evidence — [published results for the same scope, if available]
- Decision — [keep, adapt, stop or insufficient evidence]
`, planDriverName(name), snapshot.SendDate.Format("2006-01-02"), p.Scope(), p.Baseline())
}
