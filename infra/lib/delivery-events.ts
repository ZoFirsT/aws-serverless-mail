import { Duration } from 'aws-cdk-lib';
import * as cloudwatch from 'aws-cdk-lib/aws-cloudwatch';
import * as cloudwatchActions from 'aws-cdk-lib/aws-cloudwatch-actions';
import type * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as events from 'aws-cdk-lib/aws-events';
import * as targets from 'aws-cdk-lib/aws-events-targets';
import * as iam from 'aws-cdk-lib/aws-iam';
import { SqsEventSource } from 'aws-cdk-lib/aws-lambda-event-sources';
import type * as s3 from 'aws-cdk-lib/aws-s3';
import * as ses from 'aws-cdk-lib/aws-ses';
import type * as sns from 'aws-cdk-lib/aws-sns';
import * as sqs from 'aws-cdk-lib/aws-sqs';
import { Construct } from 'constructs';
import { alarmOnErrors } from './alarms';
import { goFunction } from './go-code';
import {
  DSN_PREFIX,
  EVENTS_FUNCTION_NAME,
  SES_CONFIGURATION_SET_NAME,
  SES_EVENTS_DLQ_NAME,
  SES_EVENTS_QUEUE_NAME,
  SES_EVENTS_RULE_NAME,
} from './names';
import { grantScopedWrites, grantTableReads, type ScopedWrite } from './table-grants';

const FUNCTION_TIMEOUT = Duration.seconds(60);
/** AWS recommends at least six times the function timeout. */
const VISIBILITY_TIMEOUT = Duration.seconds(FUNCTION_TIMEOUT.toSeconds() * 6);
/**
 * An event retried every visibility timeout waits up to an hour before the
 * dead-letter queue: well past the 15 minutes it may wait for the sender
 * (settleTime in backend/internal/sesevents).
 */
const MAX_RECEIVES = 10;
const BATCH_SIZE = 10;
/** Keeps the events' table writes small next to the sender's and ingest's. */
const MAX_CONCURRENCY = 2;
const QUEUE_RETENTION = Duration.days(14);
/**
 * SES's first events of a message can come before the sender has recorded
 * it (SNT#) and kept its Sent copy; holding each event this long lets most
 * find both on their first try instead of waiting a visibility timeout.
 */
const DELIVERY_DELAY = Duration.seconds(30);
const ALARM_PERIOD = Duration.minutes(5);

/** SES's events for a message, as backend/internal/sesevents reads them. */
const EVENT_TYPES = [
  ses.EmailSendingEvent.SEND,
  ses.EmailSendingEvent.REJECT,
  ses.EmailSendingEvent.BOUNCE,
  ses.EmailSendingEvent.COMPLAINT,
  ses.EmailSendingEvent.DELIVERY,
  ses.EmailSendingEvent.DELIVERY_DELAY,
];
/** The same types as `detail.eventType` names them in an event. */
const DETAIL_EVENT_TYPES = ['Send', 'Reject', 'Bounce', 'Complaint', 'Delivery', 'DeliveryDelay'];

/**
 * What the events function writes: a recipient state on the Sent copy, a
 * report delivered to the sender's Inbox (as a delivery writes), and its
 * own counts. It never writes SNT#, which only the sender does.
 */
const EVENTS_WRITES: readonly ScopedWrite[] = [
  // The Sent copy and #STATE; a report's message, folder counts and marker.
  // IAM cannot limit sort keys, so this is every item of a user's partition,
  // as for ingest and the sender.
  { keys: ['USR#*'], actions: ['dynamodb:PutItem', 'dynamodb:UpdateItem'] },
  // A report's thread index and the reference count of its raw message.
  { keys: ['MID#*', 'BLOB#*'], actions: ['dynamodb:UpdateItem'] },
  // Each event counted once, then the domain's daily counts.
  { keys: ['EVT#*'], actions: ['dynamodb:PutItem'] },
  { keys: ['EVC#*'], actions: ['dynamodb:UpdateItem'] },
  // The audit entry of a suspension.
  { keys: ['AUD#*'], actions: ['dynamodb:PutItem'] },
];

export interface DeliveryEventsProps {
  readonly configurationSet: ses.IConfigurationSet;
  readonly table: dynamodb.ITable;
  readonly bucket: s3.IBucket;
  readonly alarmTopic: sns.ITopic;
}

/**
 * Delivery events (#20, architecture section 5): the configuration set
 * publishes SES's events to the default event bus; a rule queues this
 * project's; the events function records each recipient's state on the Sent
 * copy, reports failures to the sender, and suspends a domain whose bounce
 * or complaint rate is too high.
 */
export class DeliveryEvents extends Construct {
  constructor(scope: Construct, id: string, props: DeliveryEventsProps) {
    super(scope, id);
    const bus = events.EventBus.fromEventBusName(this, 'DefaultBus', 'default');
    new ses.ConfigurationSetEventDestination(this, 'Destination', {
      configurationSet: props.configurationSet,
      destination: ses.EventDestination.eventBus(bus),
      events: EVENT_TYPES,
    });
    const { queue, dlq } = this.createQueues();
    new events.Rule(this, 'Rule', {
      ruleName: SES_EVENTS_RULE_NAME,
      description: "SES delivery events of the platform's configuration set",
      eventBus: bus,
      // The account's SES is shared (ADR-012): only this configuration set's events.
      eventPattern: {
        source: ['aws.ses'],
        detail: {
          eventType: DETAIL_EVENT_TYPES,
          mail: { tags: { 'ses:configuration-set': [SES_CONFIGURATION_SET_NAME] } },
        },
      },
      // An event EventBridge cannot queue goes to the same DLQ, and its alarm.
      targets: [new targets.SqsQueue(queue, { deadLetterQueue: dlq })],
    });
    this.createFunction(queue, props);
    const alarm = new cloudwatch.Alarm(this, 'DlqAlarm', {
      alarmName: `${SES_EVENTS_DLQ_NAME}-not-empty`,
      alarmDescription: 'An SES delivery event failed for an hour. Check the events function logs, fix, then redrive the DLQ.',
      metric: dlq.metricApproximateNumberOfMessagesVisible({ period: ALARM_PERIOD, statistic: 'Maximum' }),
      threshold: 1,
      evaluationPeriods: 1,
      comparisonOperator: cloudwatch.ComparisonOperator.GREATER_THAN_OR_EQUAL_TO_THRESHOLD,
      treatMissingData: cloudwatch.TreatMissingData.NOT_BREACHING,
    });
    alarm.addAlarmAction(new cloudwatchActions.SnsAction(props.alarmTopic));
  }

  private createQueues(): { queue: sqs.Queue; dlq: sqs.Queue } {
    const dlq = new sqs.Queue(this, 'DLQ', {
      queueName: SES_EVENTS_DLQ_NAME,
      retentionPeriod: QUEUE_RETENTION,
      encryption: sqs.QueueEncryption.SQS_MANAGED,
      enforceSSL: true,
    });
    const queue = new sqs.Queue(this, 'Queue', {
      queueName: SES_EVENTS_QUEUE_NAME,
      retentionPeriod: QUEUE_RETENTION,
      visibilityTimeout: VISIBILITY_TIMEOUT,
      deliveryDelay: DELIVERY_DELAY,
      encryption: sqs.QueueEncryption.SQS_MANAGED,
      enforceSSL: true,
      deadLetterQueue: { queue: dlq, maxReceiveCount: MAX_RECEIVES },
    });
    return { queue, dlq };
  }

  private createFunction(queue: sqs.Queue, { table, bucket, alarmTopic }: DeliveryEventsProps): void {
    const fn = goFunction(this, 'Function', EVENTS_FUNCTION_NAME, 'events', {
      description: 'Records SES delivery events, reports failures and pauses abusive domains',
      timeout: FUNCTION_TIMEOUT,
      environment: {
        TABLE_NAME: table.tableName,
        BUCKET_NAME: bucket.bucketName,
        ALARM_TOPIC_ARN: alarmTopic.topicArn,
      },
    });
    grantTableReads(fn, table);
    grantScopedWrites(fn, table, EVENTS_WRITES);
    // A rate breach pauses a domain's sending and changes nothing else: not its
    // catch-all, DKIM or onboarding state (store.UpdateDomain names only PK,
    // sendingPaused, and status, which it compares). A request without an
    // attribute list is refused.
    fn.addToRolePolicy(
      new iam.PolicyStatement({
        actions: ['dynamodb:UpdateItem'],
        resources: [table.tableArn],
        conditions: {
          'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['DOM#*'] },
          'ForAllValues:StringEquals': { 'dynamodb:Attributes': ['PK', 'SK', 'sendingPaused', 'status'] },
          Null: { 'dynamodb:LeadingKeys': 'false', 'dynamodb:Attributes': 'false' },
        },
      }),
    );
    fn.addToRolePolicy(
      new iam.PolicyStatement({
        actions: ['s3:PutObject'],
        resources: [bucket.arnForObjects(`${DSN_PREFIX}*`), bucket.arnForObjects('parsed/*')],
      }),
    );
    alarmTopic.grantPublish(fn);
    alarmOnErrors(this, fn, EVENTS_FUNCTION_NAME, alarmTopic, 'delivery reports and sending pauses wait');
    fn.addEventSource(
      new SqsEventSource(queue, {
        batchSize: BATCH_SIZE,
        reportBatchItemFailures: true,
        maxConcurrency: MAX_CONCURRENCY,
      }),
    );
  }
}
