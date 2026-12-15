package sesevents

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sns"
)

// maxSubjectBytes is SNS's limit on an email subject.
const maxSubjectBytes = 99

// SNSAPI is the part of the SNS client the notifier uses.
type SNSAPI interface {
	Publish(ctx context.Context, in *sns.PublishInput, opts ...func(*sns.Options)) (*sns.PublishOutput, error)
}

// SNSNotifier implements Notifier with the platform's alarm topic.
type SNSNotifier struct {
	Client   SNSAPI
	TopicARN string
}

// Notify implements Notifier.
func (n SNSNotifier) Notify(ctx context.Context, subject, body string) error {
	if len(subject) > maxSubjectBytes {
		subject = strings.ToValidUTF8(subject[:maxSubjectBytes], "")
	}
	_, err := n.Client.Publish(ctx, &sns.PublishInput{
		TopicArn: aws.String(n.TopicARN), Subject: aws.String(subject), Message: aws.String(body),
	})
	if err != nil {
		return fmt.Errorf("sns publish: %w", err)
	}
	return nil
}
