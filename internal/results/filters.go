package results

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"

	"entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/sqljson"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/hrattribute"
	"github.com/devuo/opendx/internal/ent/person"
	"github.com/devuo/opendx/internal/ent/predicate"
	"github.com/devuo/opendx/internal/ent/respondent"
	"github.com/devuo/opendx/internal/ent/response"
	"github.com/devuo/opendx/internal/ent/setting"
)

var ErrInvalidFilter = errors.New("invalid results filter")

type FilterOption struct {
	Value, Label string
}

type filterChoice struct {
	FilterOption
	match  predicate.Response
	teamID *int
	// respondents selects the Respondents the filter covers, or is nil when
	// the filter depends on an answer, so only Responses can be matched.
	respondents predicate.Respondent
}

func respondentChoice(option FilterOption, match predicate.Respondent) filterChoice {
	return filterChoice{FilterOption: option, match: response.HasRespondentWith(match), respondents: match}
}

func (s *Service) teamFilters(ctx context.Context, snapshotID int) ([]filterChoice, error) {
	teams, err := s.client.Team.Query().All(ctx)
	if err != nil {
		return nil, err
	}
	names := make(map[int]string)
	children := make(map[int][]int)
	for _, team := range teams {
		names[team.ID] = team.Name
		if team.ParentID != nil {
			children[*team.ParentID] = append(children[*team.ParentID], team.ID)
		}
	}
	// Include Teams recorded at open even if they have since been deleted.
	historical, err := s.client.Respondent.Query().Where(respondent.SnapshotIDEQ(snapshotID)).
		Select(respondent.FieldTeamID, respondent.FieldTeamName).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range historical {
		if _, ok := names[r.TeamID]; !ok {
			names[r.TeamID] = r.TeamName
		}
	}
	var choices []filterChoice
	for id, name := range names {
		ids := []int{id}
		for i := 0; i < len(ids); i++ {
			ids = append(ids, children[ids[i]]...)
		}
		choice := respondentChoice(
			FilterOption{Value: "team:" + strconv.Itoa(id), Label: name},
			respondent.TeamIDIn(ids...),
		)
		choice.teamID = &id
		choices = append(choices, choice)
	}
	slices.SortFunc(choices, func(a, b filterChoice) int {
		return cmp.Or(cmp.Compare(a.Label, b.Label), cmp.Compare(a.Value, b.Value))
	})
	return choices, nil
}

func (s *Service) attributeFilters(ctx context.Context) ([]filterChoice, error) {
	var choices []filterChoice
	// Self-reported Attributes are only ever appended to the settings, so the
	// current list covers every Snapshot and a key keeps its meaning. A filter
	// stays valid when switching to a Snapshot that predates the Attribute.
	set, err := s.client.Setting.Query().Order(ent.Asc(setting.FieldID)).First(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return nil, err
	}
	if set != nil {
		for i, attribute := range set.SelfReportedAttributes {
			key := strconv.Itoa(i + 1)
			for j, label := range attribute.Options {
				value := j + 1
				choices = append(choices, filterChoice{
					FilterOption: FilterOption{
						Value: "self:" + key + ":" + strconv.Itoa(value),
						Label: attribute.Name + ": " + label,
					},
					match: selfReportedAttribute(key, value),
				})
			}
		}
	}
	attributes, err := s.hrAttributeValues(ctx)
	if err != nil {
		return nil, err
	}
	for _, attribute := range attributes {
		choices = append(choices, respondentChoice(
			FilterOption{
				Value: attribute.filterValue(),
				Label: attribute.Key + ": " + attribute.Value,
			},
			respondent.HasPersonWith(person.HasHrAttributesWith(
				hrattribute.KeyEQ(attribute.Key), hrattribute.ValueEQ(attribute.Value),
			)),
		))
	}
	return choices, nil
}

type hrAttributeValue struct{ Key, Value string }

func (a hrAttributeValue) filterValue() string {
	return "hr:" + url.QueryEscape(a.Key) + ":" + url.QueryEscape(a.Value)
}

func (s *Service) hrAttributeValues(ctx context.Context) ([]hrAttributeValue, error) {
	var attributes []hrAttributeValue
	err := s.client.HRAttribute.Query().
		Order(hrattribute.ByKey(), hrattribute.ByValue()).
		GroupBy(hrattribute.FieldKey, hrattribute.FieldValue).Scan(ctx, &attributes)
	return attributes, err
}

func selfReportedAttribute(key string, value int) predicate.Response {
	return predicate.Response(func(s *sql.Selector) {
		s.Where(sqljson.ValueEQ(s.C(response.FieldAttributes), value, sqljson.Path(key)))
	})
}
