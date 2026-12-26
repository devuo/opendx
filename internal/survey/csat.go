package survey

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/devuo/opendx/internal/db"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/csatitem"
	"github.com/devuo/opendx/internal/ent/hrattribute"
	"github.com/devuo/opendx/internal/ent/schema"
)

var (
	ErrCSATFields       = errors.New("Enter a name for the CSAT item.")
	ErrCSATItemNotFound = errors.New("CSAT item not found.")
	ErrAudienceChoice   = errors.New("Choose Teams and Attribute values from the list.")
)

// CSATCommentNeedsConfirmation identifies items whose Audience could let a
// viewer infer a self-reported Attribute answer from a named Comment.
func CSATCommentNeedsConfirmation(item schema.SnapshotQuestion) bool {
	if item.Audience == nil {
		return false
	}
	return slices.ContainsFunc(item.Audience.Attributes, func(a schema.AudienceAttribute) bool {
		return a.Source == schema.AttributeSelfReported
	})
}

// CSATItem is a CSAT item in the library, with its Audience described.
type CSATItem struct {
	Key, Name, Description string
	Selected               bool
	Audience               schema.CSATAudience
	// AudienceLabel describes the Audience, e.g. "Everyone".
	AudienceLabel string
}

// AudienceOption is a Team or Attribute value an Audience can include.
type AudienceOption struct {
	Value, Label string
	// Depth is a Team's depth in the Team tree.
	Depth    int
	Selected bool
}

// AudienceEditor is what the Audience page of a CSAT item shows.
type AudienceEditor struct {
	Item       CSATItem
	Teams      []AudienceOption
	Attributes []AudienceOption
}

// CSATItems returns the active CSAT items in library order.
func (s *Service) CSATItems(ctx context.Context) ([]CSATItem, error) {
	rows, err := db.Client(ctx, s.ent).CSATItem.Query().Where(csatitem.Archived(false)).
		Order(ent.Asc(csatitem.FieldPosition, csatitem.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	options, err := audienceOptions(ctx, s.ent)
	if err != nil {
		return nil, err
	}
	out := make([]CSATItem, len(rows))
	for i, row := range rows {
		out[i] = CSATItem{
			Key: row.Key, Name: row.Name, Description: row.Description, Selected: row.Selected,
			Audience: row.Audience, AudienceLabel: options.label(row.Audience),
		}
	}
	return out, nil
}

// UnknownCSATItemError is returned when a selection names a CSAT item that
// isn't in the library.
type UnknownCSATItemError struct{ Key string }

func (e *UnknownCSATItemError) Error() string { return fmt.Sprintf("no CSAT item with key %q", e.Key) }

// SelectCSATItems makes keys the CSAT items in the next Snapshot, replacing
// the previous selection.
func (s *Service) SelectCSATItems(ctx context.Context, keys []string) error {
	return s.withTx(ctx, func(tx *ent.Tx) error {
		c := tx.Client()
		known, err := c.CSATItem.Query().Where(csatitem.Archived(false), csatitem.KeyIn(keys...)).Select(csatitem.FieldKey).Strings(ctx)
		if err != nil {
			return err
		}
		for _, k := range keys {
			if !slices.Contains(known, k) {
				return &UnknownCSATItemError{Key: k}
			}
		}
		if err := c.CSATItem.Update().Where(csatitem.KeyNotIn(keys...)).SetSelected(false).Exec(ctx); err != nil {
			return err
		}
		return c.CSATItem.Update().Where(csatitem.KeyIn(keys...)).SetSelected(true).Exec(ctx)
	})
}

// CreateCSATItem adds a custom CSAT item to the library and selects it.
func (s *Service) CreateCSATItem(ctx context.Context, name, description string) error {
	name, description = strings.TrimSpace(name), strings.TrimSpace(description)
	if name == "" {
		return ErrCSATFields
	}
	position := 0
	last, err := db.Client(ctx, s.ent).CSATItem.Query().Order(ent.Desc(csatitem.FieldPosition)).First(ctx)
	switch {
	case err == nil:
		position = last.Position + 1
	case !ent.IsNotFound(err):
		return err
	}
	return db.Client(ctx, s.ent).CSATItem.Create().SetKey("custom-" + uuid.NewString()).SetName(name).
		SetDescription(description).SetPosition(position).SetSelected(true).Exec(ctx)
}

// CSATAudience returns the Audience page of an active CSAT item.
func (s *Service) CSATAudience(ctx context.Context, key string) (AudienceEditor, error) {
	row, err := db.Client(ctx, s.ent).CSATItem.Query().Where(csatitem.KeyEQ(key), csatitem.Archived(false)).Only(ctx)
	if ent.IsNotFound(err) {
		return AudienceEditor{}, ErrCSATItemNotFound
	}
	if err != nil {
		return AudienceEditor{}, err
	}
	options, err := audienceOptions(ctx, s.ent)
	if err != nil {
		return AudienceEditor{}, err
	}
	editor := AudienceEditor{Item: CSATItem{
		Key: row.Key, Name: row.Name, Description: row.Description, Selected: row.Selected,
		Audience: row.Audience, AudienceLabel: options.label(row.Audience),
	}}
	for _, team := range options.teams {
		team.Selected = slices.Contains(row.Audience.TeamIDs, team.id)
		editor.Teams = append(editor.Teams, team.AudienceOption)
	}
	for _, attribute := range options.attributes {
		attribute.Selected = slices.Contains(row.Audience.Attributes, attribute.attribute)
		editor.Attributes = append(editor.Attributes, attribute.AudienceOption)
	}
	return editor, nil
}

// SetCSATAudience replaces a CSAT item's Audience with the chosen Team and
// Attribute option values. Choosing none makes the Audience everyone.
func (s *Service) SetCSATAudience(ctx context.Context, key string, teams, attributes []string) error {
	return s.withTx(ctx, func(tx *ent.Tx) error {
		c := tx.Client()
		options, err := audienceOptions(ctx, c)
		if err != nil {
			return err
		}
		var audience schema.CSATAudience
		for _, value := range teams {
			i := slices.IndexFunc(options.teams, func(o teamOption) bool { return o.Value == value })
			if i < 0 {
				return ErrAudienceChoice
			}
			if !slices.Contains(audience.TeamIDs, options.teams[i].id) {
				audience.TeamIDs = append(audience.TeamIDs, options.teams[i].id)
			}
		}
		for _, value := range attributes {
			i := slices.IndexFunc(options.attributes, func(o attributeOption) bool { return o.Value == value })
			if i < 0 {
				return ErrAudienceChoice
			}
			if !slices.Contains(audience.Attributes, options.attributes[i].attribute) {
				audience.Attributes = append(audience.Attributes, options.attributes[i].attribute)
			}
		}
		updated, err := c.CSATItem.Update().Where(csatitem.KeyEQ(key), csatitem.Archived(false)).SetAudience(audience).Save(ctx)
		if err == nil && updated == 0 {
			return ErrCSATItemNotFound
		}
		return err
	})
}

type teamOption struct {
	AudienceOption
	id int
}

type attributeOption struct {
	AudienceOption
	attribute schema.AudienceAttribute
}

type audienceChoices struct {
	teams      []teamOption
	attributes []attributeOption
}

// label describes an Audience with the current Team and Attribute names.
func (o audienceChoices) label(a schema.CSATAudience) string {
	if a.Everyone() {
		return "Everyone"
	}
	var parts []string
	var names []string
	for _, id := range a.TeamIDs {
		name := "Deleted Team"
		if i := slices.IndexFunc(o.teams, func(t teamOption) bool { return t.id == id }); i >= 0 {
			name = o.teams[i].Label
		}
		names = append(names, name)
	}
	if len(names) > 0 {
		parts = append(parts, "Teams: "+strings.Join(names, ", "))
	}
	names = nil
	for _, attribute := range a.Attributes {
		name := attribute.Key + ": " + attribute.Value
		if i := slices.IndexFunc(o.attributes, func(t attributeOption) bool { return t.attribute == attribute }); i >= 0 {
			name = o.attributes[i].Label
		}
		names = append(names, name)
	}
	if len(names) > 0 {
		parts = append(parts, "Attributes: "+strings.Join(names, ", "))
	}
	return strings.Join(parts, " · ")
}

// audienceOptions lists the Teams in tree order, then the self-reported and
// HR Attribute values.
func audienceOptions(ctx context.Context, c *ent.Client) (audienceChoices, error) {
	var out audienceChoices
	teams, err := c.Team.Query().All(ctx)
	if err != nil {
		return out, err
	}
	children := make(map[int][]*ent.Team)
	var roots []*ent.Team
	ids := make(map[int]bool)
	for _, t := range teams {
		ids[t.ID] = true
	}
	for _, t := range teams {
		if t.ParentID != nil && ids[*t.ParentID] {
			children[*t.ParentID] = append(children[*t.ParentID], t)
		} else {
			roots = append(roots, t)
		}
	}
	byName := func(a, b *ent.Team) int { return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID)) }
	var walk func(list []*ent.Team, depth int)
	walk = func(list []*ent.Team, depth int) {
		slices.SortFunc(list, byName)
		for _, t := range list {
			out.teams = append(out.teams, teamOption{
				AudienceOption: AudienceOption{Value: strconv.Itoa(t.ID), Label: t.Name, Depth: depth}, id: t.ID,
			})
			walk(children[t.ID], depth+1)
		}
	}
	walk(roots, 0)

	set, err := settings(ctx, c)
	if err != nil {
		return out, err
	}
	for i, attribute := range set.SelfReportedAttributes {
		for j, label := range attribute.Options {
			a := schema.AudienceAttribute{Source: schema.AttributeSelfReported, Key: strconv.Itoa(i + 1), Value: strconv.Itoa(j + 1)}
			out.attributes = append(out.attributes, attributeOption{
				AudienceOption: AudienceOption{Value: "self:" + a.Key + ":" + a.Value, Label: attribute.Name + ": " + label},
				attribute:      a,
			})
		}
	}
	var hr []struct{ Key, Value string }
	if err := c.HRAttribute.Query().Order(hrattribute.ByKey(), hrattribute.ByValue()).
		GroupBy(hrattribute.FieldKey, hrattribute.FieldValue).Scan(ctx, &hr); err != nil {
		return out, err
	}
	for _, attribute := range hr {
		out.attributes = append(out.attributes, attributeOption{
			AudienceOption: AudienceOption{
				Value: "hr:" + url.QueryEscape(attribute.Key) + ":" + url.QueryEscape(attribute.Value),
				Label: attribute.Key + ": " + attribute.Value,
			},
			attribute: schema.AudienceAttribute{Source: schema.AttributeHR, Key: attribute.Key, Value: attribute.Value},
		})
	}
	return out, nil
}

// expandAudienceTeams adds every sub-Team of the Audience's Teams.
func expandAudienceTeams(ctx context.Context, c *ent.Client, audience schema.CSATAudience) (schema.CSATAudience, error) {
	if len(audience.TeamIDs) == 0 {
		return audience, nil
	}
	teams, err := c.Team.Query().All(ctx)
	if err != nil {
		return audience, err
	}
	children := make(map[int][]int)
	for _, t := range teams {
		if t.ParentID != nil {
			children[*t.ParentID] = append(children[*t.ParentID], t.ID)
		}
	}
	ids := slices.Clone(audience.TeamIDs)
	for i := 0; i < len(ids); i++ {
		for _, child := range children[ids[i]] {
			if !slices.Contains(ids, child) {
				ids = append(ids, child)
			}
		}
	}
	audience.TeamIDs = ids
	return audience, nil
}

// inAudience says whether a Respondent belongs to a frozen CSAT Audience.
func inAudience(audience *schema.CSATAudience, teamID int, selfReported map[string]int, hr map[string]string) bool {
	if audience == nil || audience.Everyone() {
		return true
	}
	if len(audience.TeamIDs) > 0 && !slices.Contains(audience.TeamIDs, teamID) {
		return false
	}
	if len(audience.Attributes) == 0 {
		return true
	}
	for _, a := range audience.Attributes {
		switch a.Source {
		case schema.AttributeSelfReported:
			if value, ok := selfReported[a.Key]; ok && strconv.Itoa(value) == a.Value {
				return true
			}
		case schema.AttributeHR:
			if value, ok := hr[a.Key]; ok && value == a.Value {
				return true
			}
		}
	}
	return false
}
