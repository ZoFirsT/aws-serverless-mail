import { App } from 'aws-cdk-lib';
import { Template } from 'aws-cdk-lib/assertions';
import { describe, expect, it } from 'vitest';
import { FoundationStack } from '../lib/foundation-stack';

function synth(monthlyBudgetUsd = 10): Template {
  const app = new App();
  const stack = new FoundationStack(app, 'TestFoundation', {
    alertEmail: 'ops@example.com',
    monthlyBudgetUsd,
  });
  return Template.fromStack(stack);
}

describe('FoundationStack', () => {
  it('creates one monthly cost budget in USD', () => {
    const template = synth(15);

    template.resourceCountIs('AWS::Budgets::Budget', 1);
    template.hasResourceProperties('AWS::Budgets::Budget', {
      Budget: {
        BudgetType: 'COST',
        TimeUnit: 'MONTHLY',
        BudgetLimit: { Amount: 15, Unit: 'USD' },
      },
    });
  });

  it('emails the owner at 80% actual, 100% forecast and 250% actual', () => {
    const template = synth();

    const budget = Object.values(template.findResources('AWS::Budgets::Budget'))[0];
    const alerts = budget?.Properties.NotificationsWithSubscribers as Array<{
      Notification: { NotificationType: string; Threshold: number; ThresholdType: string };
      Subscribers: Array<{ SubscriptionType: string; Address: string }>;
    }>;

    expect(alerts.map((a) => [a.Notification.NotificationType, a.Notification.Threshold])).toEqual([
      ['ACTUAL', 80],
      ['FORECASTED', 100],
      ['ACTUAL', 250],
    ]);
    for (const alert of alerts) {
      expect(alert.Notification.ThresholdType).toBe('PERCENTAGE');
      expect(alert.Subscribers).toEqual([{ SubscriptionType: 'EMAIL', Address: 'ops@example.com' }]);
    }
  });

  it('has an alarm topic that emails the owner', () => {
    const template = synth();

    template.hasResourceProperties('AWS::SNS::Topic', { TopicName: 'aws-serverless-mail-alarms' });
    template.hasResourceProperties('AWS::SNS::Subscription', { Protocol: 'email', Endpoint: 'ops@example.com' });
  });
});
