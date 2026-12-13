import { Stack, type StackProps } from 'aws-cdk-lib';
import * as budgets from 'aws-cdk-lib/aws-budgets';
import * as sns from 'aws-cdk-lib/aws-sns';
import * as subscriptions from 'aws-cdk-lib/aws-sns-subscriptions';
import type { Construct } from 'constructs';
import { PROJECT_NAME } from './config';
import { ALARM_TOPIC_NAME } from './names';

export interface FoundationStackProps extends StackProps {
  readonly alertEmail: string;
  readonly monthlyBudgetUsd: number;
}

interface BudgetAlert {
  readonly type: 'ACTUAL' | 'FORECASTED';
  readonly percent: number;
}

/** 80% of budget spent, on track to exceed it, and a hard 2.5x overrun. */
const BUDGET_ALERTS: readonly BudgetAlert[] = [
  { type: 'ACTUAL', percent: 80 },
  { type: 'FORECASTED', percent: 100 },
  { type: 'ACTUAL', percent: 250 },
];

/**
 * Account-wide guardrails. The budget covers the whole account, not only this
 * project (ADR-012). Alarms from other stacks go to the owner by email; the
 * owner confirms the SNS subscription once.
 */
export class FoundationStack extends Stack {
  public readonly alarmTopic: sns.Topic;

  constructor(scope: Construct, id: string, props: FoundationStackProps) {
    super(scope, id, props);

    this.alarmTopic = new sns.Topic(this, 'AlarmTopic', { topicName: ALARM_TOPIC_NAME, displayName: 'Mail alarms' });
    this.alarmTopic.addSubscription(new subscriptions.EmailSubscription(props.alertEmail));

    new budgets.CfnBudget(this, 'MonthlyCostBudget', {
      budget: {
        budgetName: `${PROJECT_NAME}-monthly-cost`,
        budgetType: 'COST',
        timeUnit: 'MONTHLY',
        budgetLimit: { amount: props.monthlyBudgetUsd, unit: 'USD' },
      },
      notificationsWithSubscribers: BUDGET_ALERTS.map((alert) => ({
        notification: {
          notificationType: alert.type,
          comparisonOperator: 'GREATER_THAN',
          threshold: alert.percent,
          thresholdType: 'PERCENTAGE',
        },
        subscribers: [{ subscriptionType: 'EMAIL', address: props.alertEmail }],
      })),
    });
  }
}
