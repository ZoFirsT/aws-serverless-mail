import { CustomResource, Duration, Stack, type StackProps } from 'aws-cdk-lib';
import * as cloudwatch from 'aws-cdk-lib/aws-cloudwatch';
import * as cloudwatchActions from 'aws-cdk-lib/aws-cloudwatch-actions';
import type * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as iam from 'aws-cdk-lib/aws-iam';
import { SqsEventSource } from 'aws-cdk-lib/aws-lambda-event-sources';
import type * as sns from 'aws-cdk-lib/aws-sns';
import * as sqs from 'aws-cdk-lib/aws-sqs';
import type { Construct } from 'constructs';
import { alarmOnErrors } from './alarms';
import { goFunction } from './go-code';
import {
  NOTICES_DLQ_NAME,
  NOTICES_QUEUE_NAME,
  NOTIFIER_FUNCTION_NAME,
  PUSH_KEY_FUNCTION_NAME,
  PUSH_KEY_PARAMETER,
} from './names';
import { grantScopedWrites, grantTableReads } from './table-grants';

/** Each event waits at most 5 s for the push services (backend/internal/webpush). */
const NOTIFIER_TIMEOUT = Duration.seconds(60);
const NOTIFIER_MEMORY_MB = 256;
const BATCH_SIZE = 5;
/** The account's Lambda concurrency quota is low until raised (#3). */
const MAX_CONCURRENCY = 2;
const MAX_RECEIVES = 3;
/** AWS recommends at least six times the function timeout. */
const VISIBILITY_TIMEOUT = Duration.seconds(NOTIFIER_TIMEOUT.toSeconds() * 6);
/** The mail itself is safe in the mailbox; hours later, nobody wants to be told of it. */
const QUEUE_RETENTION = Duration.hours(1);
/** Nothing is worth a redrive, so the dead-letter queue, and its alarm, clear themselves. */
const DLQ_RETENTION = Duration.days(1);

export interface NotificationsStackProps extends StackProps {
  readonly table: dynamodb.ITable;
  readonly alarmTopic: sns.ITopic;
  /** Who the push services may write to about this sender: an https URL, or a bare address. */
  readonly contact: string;
}

/**
 * Notifications of new mail (#28, architecture section 12): deliveries put an
 * event, with no mail in it, on a queue; the notifier reads the message and
 * sends it, encrypted, to the push services of the user's devices.
 */
export class NotificationsStack extends Stack {
  /** Where ingest and the sender put the events. */
  readonly queue: sqs.IQueue;
  /** What browsers subscribe with. */
  readonly publicKey: string;

  constructor(scope: Construct, id: string, props: NotificationsStackProps) {
    super(scope, id, props);
    const { queue, dlq } = this.createQueues();
    this.queue = queue;
    const key = this.createKey();
    this.publicKey = key.getAttString('PublicKey');
    this.createNotifier(queue, key, props);
    this.createDlqAlarm(dlq, props.alarmTopic);
  }

  private createQueues(): { queue: sqs.Queue; dlq: sqs.Queue } {
    const dlq = new sqs.Queue(this, 'NoticesDLQ', {
      queueName: NOTICES_DLQ_NAME,
      retentionPeriod: DLQ_RETENTION,
      encryption: sqs.QueueEncryption.SQS_MANAGED,
      enforceSSL: true,
    });
    const queue = new sqs.Queue(this, 'NoticesQueue', {
      queueName: NOTICES_QUEUE_NAME,
      retentionPeriod: QUEUE_RETENTION,
      visibilityTimeout: VISIBILITY_TIMEOUT,
      encryption: sqs.QueueEncryption.SQS_MANAGED,
      enforceSSL: true,
      deadLetterQueue: { queue: dlq, maxReceiveCount: MAX_RECEIVES },
    });
    return { queue, dlq };
  }

  private get keyArn(): string {
    return this.formatArn({ service: 'ssm', resource: 'parameter', resourceName: PUSH_KEY_PARAMETER.slice(1) });
  }

  /** CloudFormation cannot create a SecureString, so a custom resource makes the key, once. */
  private createKey(): CustomResource {
    const fn = goFunction(this, 'PushKeyFunction', PUSH_KEY_FUNCTION_NAME, 'push-key', {
      description: 'Makes the Web Push key once (custom resource)',
      memorySize: 128,
      timeout: Duration.seconds(30),
    });
    // The parameter uses the account's own SSM key, which needs no grant.
    const access = new iam.Policy(this, 'PushKeyAccess', {
      statements: [new iam.PolicyStatement({ actions: ['ssm:GetParameter', 'ssm:PutParameter'], resources: [this.keyArn] })],
      roles: [fn.role as iam.IRole],
    });
    const key = new CustomResource(this, 'PushKey', {
      serviceToken: fn.functionArn,
      resourceType: 'Custom::PushKey',
      properties: { ParameterName: PUSH_KEY_PARAMETER },
    });
    key.node.addDependency(access);
    return key;
  }

  private createNotifier(queue: sqs.Queue, key: CustomResource, { table, alarmTopic, contact }: NotificationsStackProps): void {
    const fn = goFunction(this, 'NotifierFunction', NOTIFIER_FUNCTION_NAME, 'notifier', {
      description: "Tells users' devices of new mail (Web Push)",
      memorySize: NOTIFIER_MEMORY_MB,
      timeout: NOTIFIER_TIMEOUT,
      environment: { TABLE_NAME: table.tableName, PUSH_KEY_PARAMETER, PUSH_CONTACT: contact },
    });
    grantTableReads(fn, table);
    // It forgets devices that are gone, and can change nothing else: no mail, no settings.
    grantScopedWrites(fn, table, [{ keys: ['PUSH#*'], actions: ['dynamodb:UpdateItem'], attributes: ['PK', 'SK', 'devices'] }]);
    fn.addToRolePolicy(new iam.PolicyStatement({ actions: ['ssm:GetParameter'], resources: [this.keyArn] }));
    fn.node.addDependency(key);
    alarmOnErrors(this, fn, NOTIFIER_FUNCTION_NAME, alarmTopic, 'nobody is told of new mail, which still arrives');
    fn.addEventSource(
      new SqsEventSource(queue, { batchSize: BATCH_SIZE, reportBatchItemFailures: true, maxConcurrency: MAX_CONCURRENCY }),
    );
  }

  private createDlqAlarm(dlq: sqs.Queue, alarmTopic: sns.ITopic): void {
    const alarm = new cloudwatch.Alarm(this, 'DlqAlarm', {
      alarmName: `${NOTICES_DLQ_NAME}-not-empty`,
      alarmDescription: `New-mail notifications failed ${MAX_RECEIVES} times; the mail itself arrived. Check the notifier logs. The queue clears itself after a day.`,
      metric: dlq.metricApproximateNumberOfMessagesVisible({ period: Duration.minutes(5), statistic: 'Maximum' }),
      threshold: 1,
      evaluationPeriods: 1,
      comparisonOperator: cloudwatch.ComparisonOperator.GREATER_THAN_OR_EQUAL_TO_THRESHOLD,
      treatMissingData: cloudwatch.TreatMissingData.NOT_BREACHING,
    });
    alarm.addAlarmAction(new cloudwatchActions.SnsAction(alarmTopic));
  }
}
