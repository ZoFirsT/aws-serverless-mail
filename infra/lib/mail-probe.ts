import { Duration, type Stack } from 'aws-cdk-lib';
import * as cloudwatch from 'aws-cdk-lib/aws-cloudwatch';
import * as cloudwatchActions from 'aws-cdk-lib/aws-cloudwatch-actions';
import * as events from 'aws-cdk-lib/aws-events';
import * as targets from 'aws-cdk-lib/aws-events-targets';
import * as iam from 'aws-cdk-lib/aws-iam';
import type * as sns from 'aws-cdk-lib/aws-sns';
import { PROJECT_NAME } from './config';
import { goFunction } from './go-code';
import { MAIL_PROBER_FUNCTION_NAME, MAIL_PROBER_RULE_NAME } from './names';

/** Half-way through the hour, so that a slow probe still counts in the hour the alarm adds up. */
const HOURLY = events.Schedule.cron({ minute: '30' });
/** One lost or late message is no outage; three in a row are. */
const HOURS_WITHOUT_PROBE = 3;
const PROBER_TIMEOUT = Duration.seconds(30);
const PROBER_MEMORY_MB = 128;

export interface MailProbeProps {
  readonly alarmTopic: sns.ITopic;
  /** The platform's own address; its domain must receive its mail here. */
  readonly from: string;
}

/**
 * The mail probe (#114): every hour a message goes out to the platform's own
 * domain, and ingest counts it when it comes back through the MX record. The
 * alarm is the only one that notices mail that simply stops; it also goes off
 * when the prober itself fails, so that needs no alarm of its own.
 */
export function createMailProbe(stack: Stack, { alarmTopic, from }: MailProbeProps): void {
  const fn = goFunction(stack, 'MailProberFunction', MAIL_PROBER_FUNCTION_NAME, 'mail-prober', {
    description: 'Sends a message to the platform every hour, to check that mail still arrives',
    memorySize: PROBER_MEMORY_MB,
    timeout: PROBER_TIMEOUT,
    environment: { PROBE_FROM: from },
  });
  // The identity resource takes no tag condition (ADR-012), so the sender address is the limit.
  fn.addToRolePolicy(
    new iam.PolicyStatement({
      actions: ['ses:SendEmail'],
      resources: [stack.formatArn({ service: 'ses', resource: 'identity', resourceName: '*' })],
      conditions: { StringEquals: { 'ses:FromAddress': from } },
    }),
  );
  new events.Rule(stack, 'MailProberSchedule', {
    ruleName: MAIL_PROBER_RULE_NAME,
    description: 'Runs the mail prober',
    schedule: HOURLY,
    targets: [new targets.LambdaFunction(fn, { retryAttempts: 0 })],
  });
  const alarm = new cloudwatch.Metric({
    namespace: PROJECT_NAME,
    metricName: 'ProbesReceived',
    dimensionsMap: { Service: 'Ingest' },
    statistic: 'Sum',
    period: Duration.hours(1),
  }).createAlarm(stack, 'MailStoppedAlarm', {
    alarmName: `${PROJECT_NAME}-mail-stopped`,
    alarmDescription:
      `No test message has arrived and passed DMARC for ${HOURS_WITHOUT_PROBE} hours, so other mail may not arrive either. ` +
      'Check the MX and DMARC records of the platform domain, the active SES receipt rule set, the inbound queue, whether SES sending is paused, and the logs of mail-prober and ingest.',
    threshold: 1,
    comparisonOperator: cloudwatch.ComparisonOperator.LESS_THAN_THRESHOLD,
    evaluationPeriods: HOURS_WITHOUT_PROBE,
    treatMissingData: cloudwatch.TreatMissingData.BREACHING,
  });
  const notify = new cloudwatchActions.SnsAction(alarmTopic);
  alarm.addAlarmAction(notify);
  // It also tells when mail arrives again.
  alarm.addOkAction(notify);
}
