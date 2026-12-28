package audit

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/allocationquestion"
	"github.com/devuo/opendx/internal/ent/csatitem"
	"github.com/devuo/opendx/internal/ent/driverquestion"
	"github.com/devuo/opendx/internal/ent/nudge"
	"github.com/devuo/opendx/internal/ent/outcome"
	"github.com/devuo/opendx/internal/ent/person"
	"github.com/devuo/opendx/internal/ent/snapshot"
	"github.com/devuo/opendx/internal/ent/team"
	"github.com/devuo/opendx/internal/ent/workflow"
)

type targetRef struct {
	kind string
	id   int
	key  string
}

// targetReference recognizes references on actions that record IDs. Other
// actions can store free text, including names that resemble references.
func targetReference(change Change) targetRef {
	kind, value, _ := strings.Cut(change.Target, " ")
	switch change.Action {
	case "Rename Team", "Move Team", "Set Team lead", "Delete Team":
		if kind != "Team" {
			return targetRef{}
		}
	case "Close Snapshot":
		if kind != "Snapshot" {
			return targetRef{}
		}
	case "Cancel Nudge":
		if kind != "Nudge" {
			return targetRef{}
		}
	case "Recover Admin", "Set Admin flag", "Assign Team", "Set Attribute":
		if kind == "Person" && value != "" {
			return targetRef{kind: kind, key: value}
		}
		return targetRef{}
	case "Edit question", "Archive question":
		switch kind {
		case "driver", "workflow", "outcome", "allocation", "csat":
			return targetRef{kind: kind, key: value}
		}
		return targetRef{}
	case "Set CSAT Audience":
		if key, ok := strings.CutPrefix(change.Target, "CSAT item "); ok {
			return targetRef{kind: "csat", key: key}
		}
		return targetRef{}
	default:
		return targetRef{}
	}
	if id, err := strconv.Atoi(value); err == nil && id > 0 {
		return targetRef{kind: kind, id: id}
	}
	return targetRef{}
}

// targetNames also resolves older entries without a stored name. Queries
// are batched by kind so a page needs at most one lookup per kind.
func targetNames(ctx context.Context, client *ent.Client, refs []targetRef) (map[targetRef]string, error) {
	var teams, snapshots, nudges []int
	var people []string
	questions := make(map[string][]string)
	for _, ref := range refs {
		switch ref.kind {
		case "Team":
			teams = append(teams, ref.id)
		case "Person":
			people = append(people, ref.key)
		case "Snapshot":
			snapshots = append(snapshots, ref.id)
		case "Nudge":
			nudges = append(nudges, ref.id)
		case "driver", "workflow", "outcome", "allocation", "csat":
			questions[ref.kind] = append(questions[ref.kind], ref.key)
		}
	}
	names := make(map[targetRef]string, len(refs))
	if len(teams) > 0 {
		rows, err := client.Team.Query().Where(team.IDIn(teams...)).Select(team.FieldID, team.FieldName).All(ctx)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			names[targetRef{kind: "Team", id: row.ID}] = row.Name
		}
	}
	if len(people) > 0 {
		rows, err := client.Person.Query().Where(person.SlackUserIDIn(people...)).
			Select(person.FieldSlackUserID, person.FieldName).All(ctx)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			names[targetRef{kind: "Person", key: row.SlackUserID}] = row.Name
		}
	}
	if len(snapshots) > 0 {
		rows, err := client.Snapshot.Query().Where(snapshot.IDIn(snapshots...)).
			Select(snapshot.FieldID, snapshot.FieldSendDate).All(ctx)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			names[targetRef{kind: "Snapshot", id: row.ID}] = "Snapshot of " + row.SendDate.UTC().Format(time.DateOnly)
		}
	}
	if len(nudges) > 0 {
		rows, err := client.Nudge.Query().Where(nudge.IDIn(nudges...)).Select(nudge.FieldID, nudge.FieldDay).All(ctx)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			names[targetRef{kind: "Nudge", id: row.ID}] = "Nudge for " + row.Day
		}
	}
	for kind, keys := range questions {
		var scan func(context.Context, any) error
		switch kind {
		case "driver":
			scan = client.DriverQuestion.Query().Where(driverquestion.KeyIn(keys...)).
				Select(driverquestion.FieldKey, driverquestion.FieldName).Scan
		case "workflow":
			scan = client.Workflow.Query().Where(workflow.KeyIn(keys...)).
				Select(workflow.FieldKey, workflow.FieldName).Scan
		case "outcome":
			scan = client.Outcome.Query().Where(outcome.KeyIn(keys...)).
				Select(outcome.FieldKey, outcome.FieldName).Scan
		case "allocation":
			scan = client.AllocationQuestion.Query().Where(allocationquestion.KeyIn(keys...)).
				Select(allocationquestion.FieldKey, allocationquestion.FieldName).Scan
		case "csat":
			scan = client.CSATItem.Query().Where(csatitem.KeyIn(keys...)).
				Select(csatitem.FieldKey, csatitem.FieldName).Scan
		}
		var rows []struct{ Key, Name string }
		if err := scan(ctx, &rows); err != nil {
			return nil, err
		}
		for _, row := range rows {
			names[targetRef{kind: kind, key: row.Key}] = row.Name
		}
	}
	return names, nil
}
