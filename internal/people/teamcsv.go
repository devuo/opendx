package people

import (
	"bufio"
	"cmp"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/devuo/opendx/internal/ent/person"
	"github.com/devuo/opendx/internal/ent/team"
	"strings"

	"github.com/devuo/opendx/internal/ent"
)

var teamCSVColumns = []string{"email", "team", "parent_team", "is_lead"}

const attributePrefix = "attribute:"

type CSVReport struct {
	Applied int
	Issues  []CSVIssue
	Changes []string
}

type CSVIssue struct {
	Line    int
	Message string
}

func (r *CSVReport) reject(line int, format string, args ...any) {
	r.Issues = append(r.Issues, CSVIssue{Line: line, Message: fmt.Sprintf(format, args...)})
}

type teamCSVRow struct {
	line                      int
	email, team, parent, lead string
	attributes                []Attribute
}

func readTeamCSV(input io.Reader) ([]teamCSVRow, CSVReport, error) {
	var report CSVReport
	buffered := bufio.NewReader(input)
	if prefix, _ := buffered.Peek(3); string(prefix) == "\uFEFF" {
		_, _ = buffered.Discard(3)
	}
	reader := csv.NewReader(buffered)
	header, err := reader.Read()
	if err != nil {
		return nil, report, fmt.Errorf("%w: expected a CSV header", ErrInvalid)
	}
	columns := make(map[string]int, len(header))
	attrs := make(map[string]bool)
	for i, name := range header {
		name = strings.TrimSpace(name)
		header[i] = name
		if _, exists := columns[name]; name == "" || exists {
			return nil, report, fmt.Errorf("%w: blank or duplicate CSV column %q", ErrInvalid, name)
		}
		columns[name] = i
		if !baseCSVColumn(name) {
			key := strings.TrimPrefix(name, attributePrefix)
			if key == "" || attrs[key] {
				return nil, report, fmt.Errorf("%w: blank or duplicate HR Attribute %q", ErrInvalid, key)
			}
			attrs[key] = true
		}
	}
	for _, name := range teamCSVColumns {
		if _, ok := columns[name]; !ok {
			return nil, report, fmt.Errorf("%w: missing CSV column %q", ErrInvalid, name)
		}
	}

	var rows []teamCSVRow
	for {
		fields, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var parseErr *csv.ParseError
			if !errors.As(err, &parseErr) {
				return nil, report, err
			}
			report.reject(parseErr.StartLine, "invalid CSV record (%v)", parseErr.Err)
			continue
		}
		line, _ := reader.FieldPos(0)
		row := teamCSVRow{
			line:   line,
			email:  strings.TrimSpace(fields[columns["email"]]),
			team:   strings.TrimSpace(fields[columns["team"]]),
			parent: strings.TrimSpace(fields[columns["parent_team"]]),
			lead:   strings.ToLower(strings.TrimSpace(fields[columns["is_lead"]])),
		}
		for i, name := range header {
			if !baseCSVColumn(name) {
				row.attributes = append(row.attributes, Attribute{strings.TrimPrefix(name, attributePrefix), strings.TrimSpace(fields[i])})
			}
		}
		if reason := row.invalidReason(); reason != "" {
			report.reject(line, "%s", reason)
			continue
		}
		rows = append(rows, row)
	}
	return rows, report, nil
}

func baseCSVColumn(name string) bool {
	switch name {
	case "email", "team", "parent_team", "is_lead":
		return true
	}
	return false
}

func (r teamCSVRow) invalidReason() string {
	switch {
	case r.lead != "" && r.lead != "false" && r.lead != "true" && r.lead != "lead_only":
		return "is_lead must be true, false, blank, or lead_only"
	case r.team == "" && (r.parent != "" || r.setsLead()):
		return "a parent Team or Team lead requires a Team"
	case r.email == "" && (r.team == "" || r.setsLead()):
		return "provide an email or a Team with no Team lead"
	case r.email == "" || r.lead == "lead_only":
		for _, a := range r.attributes {
			if a.Value != "" {
				return "HR Attributes require a Person row"
			}
		}
	}
	return ""
}

func (r teamCSVRow) setsLead() bool { return r.lead == "true" || r.lead == "lead_only" }

// ImportTeamCSV applies valid rows together and reports input errors by line.
func (s *Service) ImportTeamCSV(ctx context.Context, input io.Reader) (CSVReport, error) {
	rows, report, err := readTeamCSV(input)
	if err != nil || len(rows) == 0 {
		return report, err
	}

	err = s.tx(ctx, func(tx *ent.Tx) error {
		persons, err := tx.Person.Query().WithHrAttributes().All(ctx)
		if err != nil {
			return err
		}
		allTeams, err := tx.Team.Query().All(ctx)
		if err != nil {
			return err
		}

		byEmail := indexCSVPeople(persons)
		teams := make(map[string]*ent.Team, len(allTeams))
		names := make(map[int]string, len(allTeams))
		parents := make(map[string]string, len(allTeams))
		for _, t := range allTeams {
			teams[t.Name] = t
			names[t.ID] = t.Name
		}
		for _, t := range allTeams {
			if t.ParentID != nil {
				parents[t.Name] = names[*t.ParentID]
			}
		}

		valid, declaredParents, leads := validateCSVRows(rows, byEmail, parents, &report)

		// Create referenced Teams before linking them, including parents that
		// have no row of their own.
		for _, row := range valid {
			for _, name := range []string{row.parent, row.team} {
				if name == "" || teams[name] != nil {
					continue
				}
				t, err := tx.Team.Create().SetName(name).Save(ctx)
				if err != nil {
					return err
				}
				teams[name] = t
				report.Changes = append(report.Changes, fmt.Sprintf("Created Team %q", name))
			}
		}
		for name, parent := range declaredParents {
			t := teams[name]
			var parentID *int
			if parent != "" {
				parentID = &teams[parent].ID
			}
			if !sameCSVLink(t.ParentID, parentID) {
				update := tx.Team.UpdateOneID(t.ID).ClearParentID()
				if parentID != nil {
					update.SetParentID(*parentID)
				}
				if err := update.Exec(ctx); err != nil {
					return err
				}
				report.Changes = append(report.Changes, fmt.Sprintf("Team %q parent=%q", name, parent))
			}
		}

		slackIDs := make(map[int]string, len(persons))
		for _, p := range persons {
			slackIDs[p.ID] = p.SlackUserID
		}
		for _, row := range valid {
			p := byEmail[emailKey(row.email)]
			if p != nil {
				if err := applyTeamCSVPerson(ctx, tx, p, teams[row.team], row, &report); err != nil {
					return err
				}
				t := teams[row.team]
				if t != nil && row.lead == "false" && leads[row.team] == 0 && sameCSVLink(t.LeadID, &p.ID) {
					if err := tx.Team.UpdateOneID(t.ID).ClearLeadID().Exec(ctx); err != nil {
						return err
					}
					report.Changes = append(report.Changes, fmt.Sprintf("Cleared Team %q lead (%s)", t.Name, p.SlackUserID))
				}
			}
		}
		for name, id := range leads {
			t := teams[name]
			if !sameCSVLink(t.LeadID, &id) {
				if err := tx.Team.UpdateOneID(t.ID).SetLeadID(id).Exec(ctx); err != nil {
					return err
				}
				report.Changes = append(report.Changes, fmt.Sprintf("Team %q lead=%s", name, slackIDs[id]))
			}
		}
		report.Applied = len(valid)
		return nil
	})
	slices.Sort(report.Changes)
	slices.SortFunc(report.Issues, func(a, b CSVIssue) int { return cmp.Compare(a.Line, b.Line) })
	return report, err
}

func validateCSVRows(rows []teamCSVRow, byEmail map[string]*ent.Person, parents map[string]string, report *CSVReport) ([]teamCSVRow, map[string]string, map[string]int) {
	declaredParents := map[string]string{}
	memberships := map[int]bool{}
	leads := map[string]int{}
	valid := make([]teamCSVRow, 0, len(rows))
	// A move blocked by the current tree may be possible after another row
	// moves an ancestor. Retry those rows as long as a pass makes progress.
	for len(rows) > 0 {
		var blocked []teamCSVRow
		for _, row := range rows {
			var p *ent.Person
			if row.email != "" {
				p = byEmail[emailKey(row.email)]
				if p == nil {
					report.reject(row.line, "no unique Slack account matches %q", row.email)
					continue
				}
				if row.lead != "lead_only" && memberships[p.ID] {
					report.reject(row.line, "another Person row already matches %q", row.email)
					continue
				}
				if lead, ok := leads[row.team]; row.setsLead() && ok && lead != p.ID {
					report.reject(row.line, "another Team lead was already specified for %q", row.team)
					continue
				}
			}
			if row.team != "" {
				if parent, ok := declaredParents[row.team]; ok && parent != row.parent {
					report.reject(row.line, "conflicting parent Teams for %q", row.team)
					continue
				}
				cycle := false
				for at := row.parent; at != ""; at = parents[at] {
					if at == row.team {
						cycle = true
						break
					}
				}
				if cycle {
					blocked = append(blocked, row)
					continue
				}
				declaredParents[row.team] = row.parent
				parents[row.team] = row.parent
			}
			if p != nil {
				if row.lead != "lead_only" {
					memberships[p.ID] = true
				}
				if row.setsLead() {
					leads[row.team] = p.ID
				}
			}
			valid = append(valid, row)
		}
		if len(blocked) == len(rows) {
			for _, row := range blocked {
				report.reject(row.line, "parent Team would create a cycle for %q", row.team)
			}
			break
		}
		rows = blocked
	}
	return valid, declaredParents, leads
}

func applyTeamCSVPerson(ctx context.Context, tx *ent.Tx, p *ent.Person, t *ent.Team, row teamCSVRow, report *CSVReport) error {
	if row.lead == "lead_only" {
		return nil
	}
	var teamID *int
	if t != nil {
		teamID = &t.ID
	}
	if !sameCSVLink(p.TeamID, teamID) {
		update := tx.Person.UpdateOneID(p.ID).ClearTeamID()
		if teamID != nil {
			update.SetTeamID(*teamID)
		}
		if err := update.Exec(ctx); err != nil {
			return err
		}
		report.Changes = append(report.Changes, fmt.Sprintf("Person %s Team=%q", p.SlackUserID, row.team))
	}
	existing := make(map[string]*ent.HRAttribute, len(p.Edges.HrAttributes))
	for _, a := range p.Edges.HrAttributes {
		existing[a.Key] = a
	}
	for _, a := range row.attributes {
		current := existing[a.Key]
		switch {
		case current != nil && a.Value == "":
			if err := tx.HRAttribute.DeleteOneID(current.ID).Exec(ctx); err != nil {
				return err
			}
		case current != nil && current.Value != a.Value:
			if err := tx.HRAttribute.UpdateOneID(current.ID).SetValue(a.Value).Exec(ctx); err != nil {
				return err
			}
		case current == nil && a.Value != "":
			if err := tx.HRAttribute.Create().SetPersonID(p.ID).SetKey(a.Key).SetValue(a.Value).Exec(ctx); err != nil {
				return err
			}
		default:
			continue
		}
		report.Changes = append(report.Changes, fmt.Sprintf("Person %s Attribute %q=%q", p.SlackUserID, a.Key, a.Value))
	}
	return nil
}

func sameCSVLink(a, b *int) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

func emailKey(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

func indexCSVPeople(persons []*ent.Person) map[string]*ent.Person {
	byEmail := make(map[string]*ent.Person, len(persons))
	for _, p := range persons {
		key := emailKey(p.Email)
		if key == "" {
			continue
		}
		if _, exists := byEmail[key]; exists {
			byEmail[key] = nil
		} else {
			byEmail[key] = p
		}
	}
	return byEmail
}

// ExportTeamCSV writes the Team tree, memberships, Team leads and HR
// Attributes from a single database snapshot.
func (s *Service) ExportTeamCSV(ctx context.Context, output io.Writer) error {
	var persons []*ent.Person
	var teams []*ent.Team
	if err := s.tx(ctx, func(tx *ent.Tx) error {
		var err error
		persons, err = tx.Person.Query().WithHrAttributes().Order(ent.Asc(person.FieldSlackUserID)).All(ctx)
		if err != nil {
			return err
		}
		teams, err = tx.Team.Query().Order(ent.Asc(team.FieldName)).All(ctx)
		return err
	}); err != nil {
		return err
	}

	byEmail := indexCSVPeople(persons)
	byID := make(map[int]*ent.Person, len(persons))
	keys := map[string]bool{}
	for _, p := range persons {
		if byEmail[emailKey(p.Email)] != p {
			continue
		}
		byID[p.ID] = p
		for _, a := range p.Edges.HrAttributes {
			keys[a.Key] = true
		}
	}
	attributes := make([]string, 0, len(keys))
	for key := range keys {
		attributes = append(attributes, key)
	}
	slices.Sort(attributes)
	header := slices.Clone(teamCSVColumns)
	for _, key := range attributes {
		name := key
		if baseCSVColumn(key) || strings.HasPrefix(key, attributePrefix) {
			name = attributePrefix + key
		}
		header = append(header, name)
	}
	columns := make(map[string]int, len(attributes))
	for i, key := range attributes {
		columns[key] = len(teamCSVColumns) + i
	}

	writer := csv.NewWriter(output)
	if err := writer.Write(header); err != nil {
		return err
	}
	teamByID := make(map[int]*ent.Team, len(teams))
	for _, t := range teams {
		teamByID[t.ID] = t
	}
	record := func(p *ent.Person, t *ent.Team, lead string) []string {
		fields := make([]string, len(header))
		fields[3] = lead
		if p != nil {
			fields[0] = p.Email
		}
		if t != nil {
			fields[1] = t.Name
			if t.ParentID != nil {
				fields[2] = teamByID[*t.ParentID].Name
			}
		}
		return fields
	}

	for _, t := range teams {
		if err := writer.Write(record(nil, t, "")); err != nil {
			return err
		}
		if t.LeadID != nil {
			lead := byID[*t.LeadID]
			if lead != nil && !sameCSVLink(lead.TeamID, &t.ID) {
				if err := writer.Write(record(lead, t, "lead_only")); err != nil {
					return err
				}
			}
		}
	}
	for _, p := range persons {
		if byID[p.ID] == nil {
			continue
		}
		var t *ent.Team
		lead := "false"
		if p.TeamID != nil {
			t = teamByID[*p.TeamID]
			if sameCSVLink(t.LeadID, &p.ID) {
				lead = "true"
			}
		}
		fields := record(p, t, lead)
		for _, a := range p.Edges.HrAttributes {
			fields[columns[a.Key]] = a.Value
		}
		if err := writer.Write(fields); err != nil {
			return err
		}
	}
	writer.Flush()
	return writer.Error()
}
