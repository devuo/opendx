// Package audit is the append-only record of changes Admins make in the web
// app or through MCP.
package audit

import (
	"context"
	"strings"
	"time"

	"github.com/devuo/opendx/internal/clock"
	"github.com/devuo/opendx/internal/db"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/auditentry"
)

// Source says where a change came from.
type Source string

const (
	Web Source = "web"
	MCP Source = "mcp"
)

// Actor is the Person who made a change.
type Actor struct {
	SlackUserID, Name string
}

// Change is one change to record.
type Change struct {
	Actor  Actor
	Source Source
	// Action says what was done, such as "Rename Team".
	Action string
	// Target names what it was done to, such as "Team 4".
	Target string
	// Details hold the values the change was made with.
	Details string
}

// Entry is a recorded change.
type Entry struct {
	Change
	ID         int
	At         time.Time
	targetName string
}

// TargetLabel returns the readable target, when a name could be resolved.
func (e Entry) TargetLabel() string {
	if e.targetName != "" {
		return e.targetName
	}
	return e.Target
}

// Log records changes and lists them.
type Log struct {
	ent   *ent.Client
	clock clock.Clock
}

// New returns a Log.
func New(client *ent.Client, c clock.Clock) *Log { return &Log{ent: client, clock: c} }

type operationKey struct{}

type operation struct {
	details     []string
	afterCommit []func()
}

// Apply commits an Admin change and its log entry together.
func (l *Log) Apply(ctx context.Context, change Change, work func(context.Context, *Change) error) error {
	op := &operation{}
	err := db.InTx(context.WithValue(ctx, operationKey{}, op), l.ent, func(ctx context.Context, tx *ent.Tx) error {
		ref := targetReference(change)
		var targetName string
		// Deletion removes the label from the directory in this transaction.
		deleting := change.Action == "Delete Team" || change.Action == "Cancel Nudge"
		if deleting {
			names, err := targetNames(ctx, tx.Client(), []targetRef{ref})
			if err != nil {
				return err
			}
			targetName = names[ref]
		}
		if err := work(ctx, &change); err != nil {
			return err
		}
		if !deleting && ref.kind != "" {
			names, err := targetNames(ctx, tx.Client(), []targetRef{ref})
			if err != nil {
				return err
			}
			targetName = names[ref]
		}
		if len(op.details) > 0 {
			if change.Details != "" {
				op.details = append([]string{change.Details}, op.details...)
			}
			change.Details = strings.Join(op.details, "; ")
		}
		return tx.AuditEntry.Create().SetAt(l.clock.Now()).
			SetActorSlackUserID(change.Actor.SlackUserID).SetActorName(change.Actor.Name).
			SetSource(auditentry.Source(change.Source)).SetAction(change.Action).
			SetTarget(change.Target).SetTargetName(targetName).SetDetails(change.Details).Exec(ctx)
	})
	if err == nil {
		for _, notify := range op.afterCommit {
			notify()
		}
	}
	return err
}

// AddDetails records applied changes that cannot be described by form or tool arguments.
func AddDetails(ctx context.Context, details ...string) {
	if op, ok := ctx.Value(operationKey{}).(*operation); ok {
		op.details = append(op.details, details...)
	}
}

// AfterCommit defers a side effect until the audited change commits.
func AfterCommit(ctx context.Context, notify func()) {
	if op, ok := ctx.Value(operationKey{}).(*operation); ok {
		op.afterCommit = append(op.afterCommit, notify)
	} else {
		notify()
	}
}

// Page returns entries in reverse insertion order, before the given entry ID.
func (l *Log) Page(ctx context.Context, before, limit int) ([]Entry, error) {
	query := l.ent.AuditEntry.Query().Order(ent.Desc(auditentry.FieldID)).Limit(limit)
	if before > 0 {
		query.Where(auditentry.IDLT(before))
	}
	rows, err := query.All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, len(rows))
	var unresolved []targetRef
	for i, row := range rows {
		out[i] = Entry{ID: row.ID, At: row.At, targetName: row.TargetName, Change: Change{
			Actor:  Actor{SlackUserID: row.ActorSlackUserID, Name: row.ActorName},
			Source: Source(row.Source), Action: row.Action, Target: row.Target, Details: row.Details,
		}}
		if row.TargetName == "" {
			if ref := targetReference(out[i].Change); ref.kind != "" {
				unresolved = append(unresolved, ref)
			}
		}
	}
	if len(unresolved) > 0 {
		names, err := targetNames(ctx, l.ent, unresolved)
		if err != nil {
			return nil, err
		}
		for i := range out {
			if out[i].targetName == "" {
				out[i].targetName = names[targetReference(out[i].Change)]
			}
		}
	}
	return out, nil
}
