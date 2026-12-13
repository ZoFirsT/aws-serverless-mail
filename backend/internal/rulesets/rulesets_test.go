package rulesets

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-lambda-go/cfn"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ses"
	sestypes "github.com/aws/aws-sdk-go-v2/service/ses/types"
)

type fakeSES struct {
	active      string
	setCalls    []string
	describeErr error
}

func (f *fakeSES) DescribeActiveReceiptRuleSet(context.Context, *ses.DescribeActiveReceiptRuleSetInput, ...func(*ses.Options)) (*ses.DescribeActiveReceiptRuleSetOutput, error) {
	if f.describeErr != nil {
		return nil, f.describeErr
	}
	if f.active == "" {
		return &ses.DescribeActiveReceiptRuleSetOutput{}, nil
	}
	return &ses.DescribeActiveReceiptRuleSetOutput{Metadata: &sestypes.ReceiptRuleSetMetadata{Name: aws.String(f.active)}}, nil
}

func (f *fakeSES) SetActiveReceiptRuleSet(_ context.Context, in *ses.SetActiveReceiptRuleSetInput, _ ...func(*ses.Options)) (*ses.SetActiveReceiptRuleSetOutput, error) {
	name := aws.ToString(in.RuleSetName)
	f.setCalls = append(f.setCalls, name)
	f.active = name
	return &ses.SetActiveReceiptRuleSetOutput{}, nil
}

func event(requestType cfn.RequestType, name, oldName string) cfn.Event {
	e := cfn.Event{RequestType: requestType, ResourceProperties: map[string]any{"RuleSetName": name}}
	if oldName != "" {
		e.OldResourceProperties = map[string]any{"RuleSetName": oldName}
	}
	return e
}

func TestHandle(t *testing.T) {
	tests := []struct {
		name       string
		active     string
		event      cfn.Event
		wantActive string
		wantSets   int
		wantErr    error
	}{
		{name: "create activates when none is active", event: event(cfn.RequestCreate, "ours", ""), wantActive: "ours", wantSets: 1},
		{name: "create is a no-op when ours is active", active: "ours", event: event(cfn.RequestCreate, "ours", ""), wantActive: "ours"},
		{name: "create refuses to replace another workload's rule set", active: "theirs", event: event(cfn.RequestCreate, "ours", ""), wantActive: "theirs", wantErr: ErrOtherRuleSetActive},
		{name: "update may replace our previous rule set", active: "ours-v1", event: event(cfn.RequestUpdate, "ours-v2", "ours-v1"), wantActive: "ours-v2", wantSets: 1},
		{name: "update still refuses a foreign rule set", active: "theirs", event: event(cfn.RequestUpdate, "ours-v2", "ours-v1"), wantActive: "theirs", wantErr: ErrOtherRuleSetActive},
		{name: "delete deactivates ours", active: "ours", event: event(cfn.RequestDelete, "ours", ""), wantActive: "", wantSets: 1},
		{name: "delete leaves another rule set alone", active: "theirs", event: event(cfn.RequestDelete, "ours", ""), wantActive: "theirs"},
		{name: "delete with nothing active is fine", event: event(cfn.RequestDelete, "ours", ""), wantActive: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &fakeSES{active: tt.active}

			physicalID, _, err := Activator{SES: client}.Handle(context.Background(), tt.event)

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Handle() error = %v, want %v", err, tt.wantErr)
			}
			if client.active != tt.wantActive || len(client.setCalls) != tt.wantSets {
				t.Errorf("active = %q after %d set calls; want %q after %d", client.active, len(client.setCalls), tt.wantActive, tt.wantSets)
			}
			if err == nil && physicalID != "active-receipt-rule-set" {
				t.Errorf("physical ID = %q", physicalID)
			}
		})
	}
}

func TestHandle_RejectsMissingRuleSetName(t *testing.T) {
	_, _, err := Activator{SES: &fakeSES{}}.Handle(context.Background(), cfn.Event{RequestType: cfn.RequestCreate})

	if !errors.Is(err, ErrMissingRuleSetName) {
		t.Errorf("Handle() error = %v, want ErrMissingRuleSetName", err)
	}
}

func TestHandle_ReturnsSESErrors(t *testing.T) {
	cause := errors.New("throttled")

	_, _, err := Activator{SES: &fakeSES{describeErr: cause}}.Handle(context.Background(), event(cfn.RequestCreate, "ours", ""))

	if !errors.Is(err, cause) {
		t.Errorf("Handle() error = %v, want the SES error", err)
	}
}
