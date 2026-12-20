import { Duration, Stack, type StackProps } from 'aws-cdk-lib';
import * as cloudwatch from 'aws-cdk-lib/aws-cloudwatch';
import * as cloudwatchActions from 'aws-cdk-lib/aws-cloudwatch-actions';
import type * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as iam from 'aws-cdk-lib/aws-iam';
import { SqsEventSource } from 'aws-cdk-lib/aws-lambda-event-sources';
import type * as s3 from 'aws-cdk-lib/aws-s3';
import * as ses from 'aws-cdk-lib/aws-ses';
import type * as sns from 'aws-cdk-lib/aws-sns';
import * as sqs from 'aws-cdk-lib/aws-sqs';
import type { Construct } from 'constructs';
import { alarmOnErrors } from './alarms';
import { DeliveryEvents } from './delivery-events';
import { goFunction } from './go-code';
import {
  DSN_PREFIX,
  ENVELOPE_PREFIX,
  OUTBOUND_DLQ_NAME,
  OUTBOUND_PREFIX,
  OUTBOUND_QUEUE_NAME,
  SENDER_FUNCTION_NAME,
  SES_CONFIGURATION_SET_NAME,
} from './names';
import { grantScopedWrites, grantTableReads, type ScopedWrite } from './table-grants';

const SENDER_TIMEOUT = Duration.seconds(60);
/** Messages up to 40 MB are read and parsed in memory, as ingest does. */
const SENDER_MEMORY_MB = 1024;
/**
 * The account's Lambda concurrency quota is low until raised (#3), so no
 * reserved concurrency: two concurrent senders stay far under SES's
 * 14 messages a second.
 */
const MAX_SENDER_CONCURRENCY = 2;
/** Five messages of up to 40 MB fit in one invocation's minute. */
const BATCH_SIZE = 5;
const MAX_RECEIVES = 5;
const QUEUE_RETENTION = Duration.days(14);
/** AWS recommends at least six times the function timeout. */
const VISIBILITY_TIMEOUT = Duration.seconds(SENDER_TIMEOUT.toSeconds() * 6);
const ALARM_PERIOD = Duration.minutes(5);
/** Mail should leave within seconds; a quarter hour means the sender is stuck. */
const MAX_QUEUE_AGE = Duration.minutes(15);
/**
 * SES reviews an account at a 5% bounce rate and a 0.1% complaint rate; the
 * alarms fire before that, while there is time to act (#20 automates it).
 */
const BOUNCE_RATE_ALARM = 0.04;
/** Every alarm here fires on one period at or above its threshold; no data is fine. */
const AT_OR_ABOVE_ONCE = {
  evaluationPeriods: 1,
  comparisonOperator: cloudwatch.ComparisonOperator.GREATER_THAN_OR_EQUAL_TO_THRESHOLD,
  treatMissingData: cloudwatch.TreatMissingData.NOT_BREACHING,
};
const COMPLAINT_RATE_ALARM = 0.0008;

/**
 * The sender writes what a delivery writes, as ingest does, its SES marker,
 * and the limits of the automatic replies and forwards it starts for local
 * mail; nothing else. It cannot change domains, addresses or principals,
 * which its checks of who may send read.
 */
const SENDER_WRITES: readonly ScopedWrite[] = [
  // #STATE, folders, messages and delivery markers of the recipients and the sender.
  { keys: ['USR#*'], actions: ['dynamodb:PutItem', 'dynamodb:UpdateItem'] },
  // Thread index and the reference count of the shared raw message.
  { keys: ['MID#*', 'BLOB#*'], actions: ['dynamodb:UpdateItem'] },
  // SES took the message.
  { keys: ['SNT#*'], actions: ['dynamodb:PutItem'] },
  // One automatic reply per sender and one forward per message (#23, #114).
  { keys: ['VAC#*', 'FWD#*'], actions: ['dynamodb:PutItem', 'dynamodb:UpdateItem'] },
  // Their daily counts.
  { keys: ['ARC#*', 'FWC#*'], actions: ['dynamodb:UpdateItem'] },
];

export interface OutboundStackProps extends StackProps {
  readonly table: dynamodb.ITable;
  readonly bucket: s3.IBucket;
  readonly alarmTopic: sns.ITopic;
  /** Events of new mail between users, for the notifier (#28). */
  readonly noticesQueue: sqs.IQueue;
}

/**
 * Outbound mail (architecture section 5): the send API puts a message in the
 * bucket's outbox and its ID on this queue; the sender delivers it, to local
 * mailboxes directly and to everyone else through SES with the project's
 * configuration set.
 */
export class OutboundStack extends Stack {
  readonly queue: sqs.IQueue;

  constructor(scope: Construct, id: string, props: OutboundStackProps) {
    super(scope, id, props);
    const { queue, dlq } = this.createQueues();
    this.queue = queue;
    const configurationSet = new ses.ConfigurationSet(this, 'ConfigurationSet', {
      configurationSetName: SES_CONFIGURATION_SET_NAME,
      reputationMetrics: true,
      sendingEnabled: true,
    });
    this.createSender(queue, configurationSet, props);
    new DeliveryEvents(this, 'DeliveryEvents', { configurationSet, ...props });
    this.createAlarms(queue, dlq, props.alarmTopic);
  }

  private createQueues(): { queue: sqs.Queue; dlq: sqs.Queue } {
    const dlq = new sqs.Queue(this, 'OutboundDLQ', {
      queueName: OUTBOUND_DLQ_NAME,
      retentionPeriod: QUEUE_RETENTION,
      encryption: sqs.QueueEncryption.SQS_MANAGED,
      enforceSSL: true,
    });
    const queue = new sqs.Queue(this, 'OutboundQueue', {
      queueName: OUTBOUND_QUEUE_NAME,
      retentionPeriod: QUEUE_RETENTION,
      visibilityTimeout: VISIBILITY_TIMEOUT,
      encryption: sqs.QueueEncryption.SQS_MANAGED,
      enforceSSL: true,
      deadLetterQueue: { queue: dlq, maxReceiveCount: MAX_RECEIVES },
    });
    return { queue, dlq };
  }

  private createSender(queue: sqs.Queue, configurationSet: ses.ConfigurationSet, props: OutboundStackProps): void {
    const fn = goFunction(this, 'SenderFunction', SENDER_FUNCTION_NAME, 'sender', {
      description: 'Delivers queued outbound mail, locally or through SES',
      memorySize: SENDER_MEMORY_MB,
      timeout: SENDER_TIMEOUT,
      environment: {
        TABLE_NAME: props.table.tableName,
        BUCKET_NAME: props.bucket.bucketName,
        CONFIGURATION_SET: SES_CONFIGURATION_SET_NAME,
        OUTBOUND_QUEUE_URL: queue.queueUrl,
        NOTICE_QUEUE_URL: props.noticesQueue.queueUrl,
        // On the last receive the sender tells the user that the message did not go out.
        MAX_RECEIVES: String(MAX_RECEIVES),
      },
    });
    grantTableReads(fn, props.table);
    grantScopedWrites(fn, props.table, SENDER_WRITES);
    fn.addToRolePolicy(
      new iam.PolicyStatement({
        actions: ['s3:GetObject'],
        resources: [props.bucket.arnForObjects(`${OUTBOUND_PREFIX}*`), props.bucket.arnForObjects(`${ENVELOPE_PREFIX}*`)],
      }),
    );
    // Parsed copies, and reports of local recipients it could not reach (#20).
    fn.addToRolePolicy(
      new iam.PolicyStatement({
        actions: ['s3:PutObject'],
        resources: [props.bucket.arnForObjects('parsed/*'), props.bucket.arnForObjects(`${DSN_PREFIX}*`)],
      }),
    );
    // Mail between users of the platform gets automatic replies and forwards
    // as inbound mail does (#23, #114). They go through the outbox, as the
    // send API puts mail, and this function checks every job again.
    fn.addToRolePolicy(
      new iam.PolicyStatement({
        actions: ['s3:PutObject'],
        resources: [props.bucket.arnForObjects(`${OUTBOUND_PREFIX}*`), props.bucket.arnForObjects(`${ENVELOPE_PREFIX}*`)],
      }),
    );
    fn.addToRolePolicy(new iam.PolicyStatement({ actions: ['sqs:SendMessage'], resources: [queue.queueArn, props.noticesQueue.queueArn] }));
    // The sender sends raw MIME with the API v2's SendEmail, up to 40 MB with
    // attachments (#18); IAM names it SendEmail, with SendRawEmail for raw
    // content. Their identity resource takes no condition keys (no tags), so
    // this is every identity of the account and region, the shared account's
    // other workloads' included (ADR-012). The sender sends only as an
    // address the user may use on a hosted, active domain (MaySendAs), from
    // data this role cannot write, and checks every envelope again, whoever
    // wrote it (the send API, ingest or this function, for automatic replies
    // and forwards). Its code always names the configuration set; IAM cannot
    // require that.
    fn.addToRolePolicy(
      new iam.PolicyStatement({
        actions: ['ses:SendEmail', 'ses:SendRawEmail'],
        resources: [
          this.formatArn({ service: 'ses', resource: 'identity', resourceName: '*' }),
          this.formatArn({ service: 'ses', resource: 'configuration-set', resourceName: SES_CONFIGURATION_SET_NAME }),
        ],
      }),
    );
    // The queue's trigger waits for the configuration set: SES refuses a send
    // that names a set it does not have.
    fn.node.addDependency(configurationSet);
    alarmOnErrors(this, fn, SENDER_FUNCTION_NAME, props.alarmTopic, 'outbound mail waits in the queue');
    fn.addEventSource(
      new SqsEventSource(queue, {
        batchSize: BATCH_SIZE,
        reportBatchItemFailures: true,
        maxConcurrency: MAX_SENDER_CONCURRENCY,
      }),
    );
  }

  private createAlarms(queue: sqs.Queue, dlq: sqs.Queue, alarmTopic: sns.ITopic): void {
    const alarms = [
      new cloudwatch.Alarm(this, 'DlqAlarm', {
        alarmName: `${OUTBOUND_DLQ_NAME}-not-empty`,
        alarmDescription: 'Outbound mail failed 5 times. Check the sender logs, fix, then redrive the DLQ.',
        metric: dlq.metricApproximateNumberOfMessagesVisible({ period: ALARM_PERIOD, statistic: 'Maximum' }),
        threshold: 1,
        ...AT_OR_ABOVE_ONCE,
      }),
      new cloudwatch.Alarm(this, 'QueueAgeAlarm', {
        alarmName: `${OUTBOUND_QUEUE_NAME}-stuck`,
        alarmDescription: 'Outbound mail has waited 15 minutes. Check the sender logs and SES sending.',
        metric: queue.metricApproximateAgeOfOldestMessage({ period: ALARM_PERIOD, statistic: 'Maximum' }),
        threshold: MAX_QUEUE_AGE.toSeconds(),
        ...AT_OR_ABOVE_ONCE,
      }),
      this.reputationAlarm('BounceRateAlarm', 'Reputation.BounceRate', BOUNCE_RATE_ALARM, 'bounce'),
      this.reputationAlarm('ComplaintRateAlarm', 'Reputation.ComplaintRate', COMPLAINT_RATE_ALARM, 'complaint'),
    ];
    for (const alarm of alarms) {
      alarm.addAlarmAction(new cloudwatchActions.SnsAction(alarmTopic));
    }
  }

  /** The configuration set's own rate, so other workloads' mail does not count. */
  private reputationAlarm(id: string, metricName: string, threshold: number, what: string): cloudwatch.Alarm {
    return new cloudwatch.Alarm(this, id, {
      alarmName: `${SES_CONFIGURATION_SET_NAME}-${what}-rate`,
      alarmDescription: `The ${what} rate of mail sent by the platform is near the level at which SES reviews the account. Find the sender and suspend it.`,
      metric: new cloudwatch.Metric({
        namespace: 'AWS/SES',
        metricName,
        dimensionsMap: { 'ses:configuration-set': SES_CONFIGURATION_SET_NAME },
        period: Duration.hours(1),
        statistic: 'Maximum',
      }),
      threshold,
      ...AT_OR_ABOVE_ONCE,
    });
  }
}
