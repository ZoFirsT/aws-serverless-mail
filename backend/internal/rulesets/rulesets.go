// Package rulesets activates the project's SES receipt rule set from a
// CloudFormation custom resource. An account has one active rule set per
// region, shared with other workloads, so it never replaces a rule set that
// is not the project's own (ADR-012).
package rulesets

import (
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-lambda-go/cfn"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ses"
)

// physicalID is fixed: the account has at most one active rule set.
const physicalID = "active-receipt-rule-set"

var (
	// ErrOtherRuleSetActive stops a deploy that would switch off another
	// workload's inbound mail.
	ErrOtherRuleSetActive = errors.New("rulesets: another receipt rule set is active in this account and region")
	// ErrMissingRuleSetName means the custom resource has no RuleSetName property.
	ErrMissingRuleSetName = errors.New("rulesets: RuleSetName property is required")
)

// SESAPI is the part of the SES (v1) client the activator uses.
type SESAPI interface {
	DescribeActiveReceiptRuleSet(ctx context.Context, in *ses.DescribeActiveReceiptRuleSetInput, opts ...func(*ses.Options)) (*ses.DescribeActiveReceiptRuleSetOutput, error)
	SetActiveReceiptRuleSet(ctx context.Context, in *ses.SetActiveReceiptRuleSetInput, opts ...func(*ses.Options)) (*ses.SetActiveReceiptRuleSetOutput, error)
}

// Activator is the custom resource handler.
type Activator struct {
	SES SESAPI
}

// Handle implements cfn.CustomResourceFunction.
func (a Activator) Handle(ctx context.Context, event cfn.Event) (string, map[string]any, error) {
	name, _ := event.ResourceProperties["RuleSetName"].(string)
	if name == "" {
		return "", nil, ErrMissingRuleSetName
	}
	active, err := a.active(ctx)
	if err != nil {
		return "", nil, err
	}
	if event.RequestType == cfn.RequestDelete {
		if active == name {
			return physicalID, nil, a.set(ctx, "")
		}
		return physicalID, nil, nil
	}
	previous, _ := event.OldResourceProperties["RuleSetName"].(string)
	switch {
	case active == name:
		return physicalID, nil, nil
	case active != "" && active != previous:
		return "", nil, fmt.Errorf("%w: %q is active; deactivate it first or move this workload", ErrOtherRuleSetActive, active)
	default:
		return physicalID, nil, a.set(ctx, name)
	}
}

func (a Activator) active(ctx context.Context) (string, error) {
	out, err := a.SES.DescribeActiveReceiptRuleSet(ctx, &ses.DescribeActiveReceiptRuleSetInput{})
	if err != nil {
		return "", fmt.Errorf("rulesets: describe active rule set: %w", err)
	}
	if out.Metadata == nil {
		return "", nil
	}
	return aws.ToString(out.Metadata.Name), nil
}

// set activates name, or deactivates all rule sets when name is empty.
func (a Activator) set(ctx context.Context, name string) error {
	in := &ses.SetActiveReceiptRuleSetInput{}
	if name != "" {
		in.RuleSetName = aws.String(name)
	}
	if _, err := a.SES.SetActiveReceiptRuleSet(ctx, in); err != nil {
		return fmt.Errorf("rulesets: set active rule set %q: %w", name, err)
	}
	return nil
}
