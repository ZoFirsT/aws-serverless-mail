import { Duration, Stack, type StackProps } from 'aws-cdk-lib';
import * as cloudwatch from 'aws-cdk-lib/aws-cloudwatch';
import * as cloudwatchActions from 'aws-cdk-lib/aws-cloudwatch-actions';
import type * as sns from 'aws-cdk-lib/aws-sns';
import * as ssm from 'aws-cdk-lib/aws-ssm';
import type { Construct } from 'constructs';
import { PROJECT_NAME } from './config';
import {
  ADMIN_DOMAINS_FUNCTION_NAME,
  ADMIN_USERS_FUNCTION_NAME,
  API_FUNCTION_NAME,
  DASHBOARD_NAME,
  EVENTS_FUNCTION_NAME,
  HTTP_API_ID_PARAMETER,
  INBOUND_DLQ_NAME,
  INBOUND_QUEUE_NAME,
  INGEST_FUNCTION_NAME,
  MAILBOX_FUNCTION_NAME,
  NOTICES_DLQ_NAME,
  NOTICES_QUEUE_NAME,
  NOTIFIER_FUNCTION_NAME,
  OUTBOUND_DLQ_NAME,
  OUTBOUND_QUEUE_NAME,
  RECOVERY_FUNCTION_NAME,
  SENDER_FUNCTION_NAME,
  SES_CONFIGURATION_SET_NAME,
  SES_EVENTS_DLQ_NAME,
  SES_EVENTS_QUEUE_NAME,
  SIGNIN_GUARD_FUNCTION_NAME,
  SUBMIT_FUNCTION_NAME,
} from './names';

export interface ObservabilityStackProps extends StackProps {
  readonly alarmTopic: sns.ITopic;
}

/** The namespace the Go functions write their EMF metrics to (backend/internal/metrics). */
const MAIL_NAMESPACE = PROJECT_NAME;
const PERIOD = Duration.minutes(5);
const WIDE = 12;
const NARROW = 8;
const FUNCTIONS = [
  API_FUNCTION_NAME,
  MAILBOX_FUNCTION_NAME,
  SUBMIT_FUNCTION_NAME,
  ADMIN_USERS_FUNCTION_NAME,
  ADMIN_DOMAINS_FUNCTION_NAME,
  RECOVERY_FUNCTION_NAME,
  INGEST_FUNCTION_NAME,
  SENDER_FUNCTION_NAME,
  EVENTS_FUNCTION_NAME,
  NOTIFIER_FUNCTION_NAME,
  SIGNIN_GUARD_FUNCTION_NAME,
];
const QUEUES = [
  [INBOUND_QUEUE_NAME, INBOUND_DLQ_NAME],
  [OUTBOUND_QUEUE_NAME, OUTBOUND_DLQ_NAME],
  [SES_EVENTS_QUEUE_NAME, SES_EVENTS_DLQ_NAME],
  [NOTICES_QUEUE_NAME, NOTICES_DLQ_NAME],
] as const;

/** The services that offer a new message for an automatic reply and forwarding (backend/internal/newmail). */
const FORWARDING_SERVICES = ['Ingest', 'Sender'] as const;

function mailMetric(service: string, metricName: string): cloudwatch.Metric {
  return new cloudwatch.Metric({
    namespace: MAIL_NAMESPACE,
    metricName,
    dimensionsMap: { Service: service },
    statistic: 'Sum',
    period: PERIOD,
    label: `${service} ${metricName}`,
  });
}

function lambdaMetric(metricName: string, functionName: string, statistic: string): cloudwatch.Metric {
  return new cloudwatch.Metric({
    namespace: 'AWS/Lambda',
    metricName,
    dimensionsMap: { FunctionName: functionName },
    statistic,
    period: PERIOD,
    label: functionName.replace(`${PROJECT_NAME}-`, ''),
  });
}

function queueMetric(metricName: string, queueName: string): cloudwatch.Metric {
  return new cloudwatch.Metric({
    namespace: 'AWS/SQS',
    metricName,
    dimensionsMap: { QueueName: queueName },
    statistic: 'Maximum',
    period: PERIOD,
    label: queueName.replace(`${PROJECT_NAME}-`, ''),
  });
}

/**
 * Observability (#25): one dashboard of the whole platform, by resource
 * names, and the alarm that only the account sees: any function throttled.
 * The per-function alarms live with their functions.
 */
export class ObservabilityStack extends Stack {
  constructor(scope: Construct, id: string, props: ObservabilityStackProps) {
    super(scope, id, props);
    // Read at deploy time from the parameter MailApi writes: no export ties the stacks.
    this.createDashboard(ssm.StringParameter.valueForStringParameter(this, HTTP_API_ID_PARAMETER));
    this.createThrottleAlarm(props.alarmTopic);
    this.createForwardFailureAlarm(props.alarmTopic);
    this.createGaveUpAlarm(props.alarmTopic);
  }

  private createDashboard(httpApiId: string): void {
    const api = (metricName: string, statistic: string) =>
      new cloudwatch.Metric({
        namespace: 'AWS/ApiGateway',
        metricName,
        dimensionsMap: { ApiId: httpApiId, Stage: '$default' },
        statistic,
        period: PERIOD,
      });
    const reputation = (metricName: string) =>
      new cloudwatch.Metric({
        namespace: 'AWS/SES',
        metricName,
        dimensionsMap: { 'ses:configuration-set': SES_CONFIGURATION_SET_NAME },
        statistic: 'Maximum',
        period: Duration.hours(1),
      });
    new cloudwatch.Dashboard(this, 'Dashboard', {
      dashboardName: DASHBOARD_NAME,
      defaultInterval: Duration.days(1),
      widgets: [
        [
          new cloudwatch.GraphWidget({
            title: 'Mail flow',
            width: WIDE,
            left: [
              mailMetric('Ingest', 'MessagesStored'),
              mailMetric('Ingest', 'MessagesUnrouted'),
              mailMetric('Submit', 'MessagesQueued'),
              mailMetric('Sender', 'MessagesSent'),
              mailMetric('Sender', 'Undeliverable'),
              mailMetric('Sender', 'SESRejected'),
              mailMetric('Sender', 'GaveUp'),
            ],
          }),
          new cloudwatch.GraphWidget({
            title: 'SES reputation (alarms at 4% bounce, 0.08% complaint)',
            width: WIDE,
            left: [reputation('Reputation.BounceRate'), reputation('Reputation.ComplaintRate')],
          }),
        ],
        [
          new cloudwatch.GraphWidget({
            title: 'Automatic replies and forwarding',
            width: WIDE,
            // Ingest offers mail from outside; Sender offers mail between users of the platform.
            left: FORWARDING_SERVICES.flatMap((service) =>
              ['AutoReplies', 'Forwards', 'ForwardFailures'].map((name) => mailMetric(service, name)),
            ),
          }),
        ],
        [
          new cloudwatch.GraphWidget({
            title: 'Queues: oldest message (s)',
            width: NARROW,
            left: QUEUES.map(([queue]) => queueMetric('ApproximateAgeOfOldestMessage', queue)),
          }),
          new cloudwatch.GraphWidget({
            title: 'Dead-letter queues: messages',
            width: NARROW,
            left: QUEUES.map(([, dlq]) => queueMetric('ApproximateNumberOfMessagesVisible', dlq)),
          }),
          new cloudwatch.GraphWidget({
            title: 'Webmail API',
            width: NARROW,
            left: [api('Count', 'Sum'), api('4xx', 'Sum'), api('5xx', 'Sum')],
            right: [api('Latency', 'p95')],
          }),
        ],
        [
          new cloudwatch.GraphWidget({
            title: 'Function errors (crashes, timeouts)',
            width: NARROW,
            left: FUNCTIONS.map((fn) => lambdaMetric('Errors', fn, 'Sum')),
          }),
          new cloudwatch.GraphWidget({
            title: 'Function duration p95 (ms)',
            width: NARROW,
            left: FUNCTIONS.map((fn) => lambdaMetric('Duration', fn, 'p95')),
          }),
          new cloudwatch.GraphWidget({
            title: 'Account concurrency and throttles',
            width: NARROW,
            left: [new cloudwatch.Metric({ namespace: 'AWS/Lambda', metricName: 'ConcurrentExecutions', statistic: 'Maximum', period: PERIOD })],
            right: [new cloudwatch.Metric({ namespace: 'AWS/Lambda', metricName: 'Throttles', statistic: 'Sum', period: PERIOD })],
          }),
        ],
      ],
    });
  }

  /** The user gets a report and can send again, but the next message fails the same way until someone looks. */
  private createGaveUpAlarm(topic: sns.ITopic): void {
    const alarm = mailMetric('Sender', 'GaveUp').createAlarm(this, 'GaveUpAlarm', {
      alarmName: `${PROJECT_NAME}-send-gave-up`,
      alarmDescription:
        'SES did not take a message after 5 tries, and its sender got a report. Search the Sender logs for "gave up sending through SES"; check the SES daily quota and sending status.',
      threshold: 1,
      evaluationPeriods: 1,
      comparisonOperator: cloudwatch.ComparisonOperator.GREATER_THAN_OR_EQUAL_TO_THRESHOLD,
      treatMissingData: cloudwatch.TreatMissingData.NOT_BREACHING,
    });
    alarm.addAlarmAction(new cloudwatchActions.SnsAction(topic));
  }

  /**
   * A copy that could not be forwarded is not retried (a retry would store the
   * message twice), so one failure is worth a look: the user expects the copy.
   */
  private createForwardFailureAlarm(topic: sns.ITopic): void {
    const alarm = new cloudwatch.MathExpression({
      expression: 'ingest + sender',
      usingMetrics: { ingest: mailMetric('Ingest', 'ForwardFailures'), sender: mailMetric('Sender', 'ForwardFailures') },
      period: PERIOD,
      label: 'ForwardFailures',
    }).createAlarm(this, 'ForwardFailureAlarm', {
      alarmName: `${PROJECT_NAME}-forward-failed`,
      alarmDescription:
        'A copy of a new message could not be forwarded to a user\'s forwarding address, and it is not retried. Search the Ingest and Sender logs for "forwarding failed".',
      threshold: 1,
      evaluationPeriods: 1,
      comparisonOperator: cloudwatch.ComparisonOperator.GREATER_THAN_OR_EQUAL_TO_THRESHOLD,
      treatMissingData: cloudwatch.TreatMissingData.NOT_BREACHING,
    });
    alarm.addAlarmAction(new cloudwatchActions.SnsAction(topic));
  }

  /** Any throttle in the account: the concurrency quota is one for all functions (#3). */
  private createThrottleAlarm(topic: sns.ITopic): void {
    const alarm = new cloudwatch.Alarm(this, 'ThrottleAlarm', {
      alarmName: `${PROJECT_NAME}-lambda-throttled`,
      alarmDescription: 'A Lambda function in the account was throttled: the concurrency quota is used up. Check the dashboard and the quota (#3).',
      metric: new cloudwatch.Metric({ namespace: 'AWS/Lambda', metricName: 'Throttles', statistic: 'Sum', period: PERIOD }),
      threshold: 1,
      evaluationPeriods: 1,
      comparisonOperator: cloudwatch.ComparisonOperator.GREATER_THAN_OR_EQUAL_TO_THRESHOLD,
      treatMissingData: cloudwatch.TreatMissingData.NOT_BREACHING,
    });
    alarm.addAlarmAction(new cloudwatchActions.SnsAction(topic));
  }
}
