package survey

import (
	"context"
	"errors"
	"strings"

	"github.com/devuo/opendx/internal/db"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/schema"
)

var (
	ErrAttributeLimit   = errors.New("You can define up to 3 self-reported Attributes.")
	ErrAttributeOptions = errors.New("Enter 2 to 11 distinct, non-empty options.")
	ErrAttributeDetails = errors.New("Enter a name and prompt.")
)

const MaxSelfReportedAttributes = 3

func (s *Service) SelfReportedAttributes(ctx context.Context) ([]schema.SelfReportedAttribute, error) {
	set, err := settings(ctx, db.Client(ctx, s.ent))
	if err != nil {
		return nil, err
	}
	return set.SelfReportedAttributes, nil
}

func (s *Service) AddSelfReportedAttribute(ctx context.Context, attribute schema.SelfReportedAttribute) error {
	attribute.Name = strings.TrimSpace(attribute.Name)
	attribute.Prompt = strings.TrimSpace(attribute.Prompt)
	if attribute.Name == "" || attribute.Prompt == "" {
		return ErrAttributeDetails
	}
	if len(attribute.Options) < 2 || len(attribute.Options) > 11 {
		return ErrAttributeOptions
	}
	options := make([]string, len(attribute.Options))
	seen := make(map[string]bool, len(options))
	for i, label := range attribute.Options {
		label = strings.TrimSpace(label)
		if label == "" || seen[label] {
			return ErrAttributeOptions
		}
		options[i], seen[label] = label, true
	}
	attribute.Options = options

	return s.withTx(ctx, func(tx *ent.Tx) error {
		set, err := settings(ctx, tx.Client())
		if err != nil {
			return err
		}
		if len(set.SelfReportedAttributes) >= MaxSelfReportedAttributes {
			return ErrAttributeLimit
		}
		return set.Update().SetSelfReportedAttributes(append(set.SelfReportedAttributes, attribute)).Exec(ctx)
	})
}
