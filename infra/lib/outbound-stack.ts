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
import { goFunction } from './go-code';
import {
  OUTBOUND_DLQ_NAME,
  OUTBOUND_PREFIX,
  OUTBOUND_QUEUE_NAME,
  SENDER_FUNCTION_NAME,
  SES_CONFIGURATION_SET_NAME,
} from './names';

const SENDER_TIMEOUT = Duration.seconds(60);
/** Messages up to 40 MB are read and parsed in memory, as ingest does. */
const SENDER_MEMORY_MB = 1024;
/**
 * The account's Lambda concurrency quota is low until raised (#3), so no
 * reserved concurrency: two concurrent senders stay far under SES's
 * 14 messages a second.
 */
const MAX_SENDER_CONCURRENCY = 2;
const BATCH_SIZE = 10;
const MAX_RECEIVES = 5;
const QUEUE_RETENTION = Duration.days(14);
/** AWS recommends at least six times the function timeout. */
const VISIBILITY_TIMEOUT = Duration.seconds(SENDER_TIMEOUT.toSeconds() * 6);

export interface OutboundStackProps extends StackProps {
  readonly table: dynamodb.ITable;
  readonly bucket: s3.IBucket;
  readonly alarmTopic: sns.ITopic;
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
    this.createDlqAlarm(dlq, props.alarmTopic);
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
      },
    });
    // Deliveries write the same items ingest does (messages, folders, markers).
    props.table.grantReadWriteData(fn);
    props.bucket.grantRead(fn, `${OUTBOUND_PREFIX}*`);
    props.bucket.grantPut(fn, 'parsed/*');
    // Any hosted domain's identity may be the sender, including ones made
    // before identities were tagged; the configuration set is required.
    fn.addToRolePolicy(
      new iam.PolicyStatement({
        actions: ['ses:SendRawEmail'],
        resources: [
          this.formatArn({ service: 'ses', resource: 'identity', resourceName: '*' }),
          this.formatArn({ service: 'ses', resource: 'configuration-set', resourceName: SES_CONFIGURATION_SET_NAME }),
        ],
      }),
    );
    // SES refuses a send that names a configuration set it does not have.
    fn.node.addDependency(configurationSet);
    fn.addEventSource(
      new SqsEventSource(queue, {
        batchSize: BATCH_SIZE,
        reportBatchItemFailures: true,
        maxConcurrency: MAX_SENDER_CONCURRENCY,
      }),
    );
  }

  private createDlqAlarm(dlq: sqs.Queue, alarmTopic: sns.ITopic): void {
    const alarm = new cloudwatch.Alarm(this, 'DlqAlarm', {
      alarmName: `${OUTBOUND_DLQ_NAME}-not-empty`,
      alarmDescription: 'Outbound mail failed 5 times. Check the sender logs, fix, then redrive the DLQ.',
      metric: dlq.metricApproximateNumberOfMessagesVisible({ period: Duration.minutes(5), statistic: 'Maximum' }),
      threshold: 1,
      evaluationPeriods: 1,
      comparisonOperator: cloudwatch.ComparisonOperator.GREATER_THAN_OR_EQUAL_TO_THRESHOLD,
      treatMissingData: cloudwatch.TreatMissingData.NOT_BREACHING,
    });
    alarm.addAlarmAction(new cloudwatchActions.SnsAction(alarmTopic));
  }
}
