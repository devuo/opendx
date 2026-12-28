package views

import (
	"net/url"
	"strconv"

	"github.com/devuo/opendx/internal/results"
)

// DetailOrigin carries the source table's selection only for navigation.
// Item detail reports always cover the organization.
type DetailOrigin struct {
	Filter     string
	Comparison int
}

func detailOrigin(sel results.Selection) DetailOrigin {
	if sel.Filter == "" && (sel.ComparisonID == 0 || len(sel.Comparisons) > 0 && sel.ComparisonID == sel.Comparisons[0].ID) {
		return DetailOrigin{}
	}
	return DetailOrigin{Filter: sel.Filter, Comparison: sel.ComparisonID}
}

func (o DetailOrigin) detailPath(path string) string {
	q := url.Values{}
	if o.Filter != "" {
		q.Set("return_filter", o.Filter)
	}
	if o.Comparison > 0 {
		q.Set("return_compare", strconv.Itoa(o.Comparison))
	}
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

func (o DetailOrigin) tablePath(path string) string {
	q := resultsQuery(results.Selection{Filter: o.Filter, ComparisonID: o.Comparison})
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}
