import { CustomResource, Duration, Stack, type StackProps } from 'aws-cdk-lib';
import * as cloudwatch from 'aws-cdk-lib/aws-cloudwatch';
import * as cloudwatchActions from 'aws-cdk-lib/aws-cloudwatch-actions';
import type * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as iam from 'aws-cdk-lib/aws-iam';
import { SqsEventSource } from 'aws-cdk-lib/aws-lambda-event-sources';
import type * as s3 from 'aws-cdk-lib/aws-s3';
import * as ses from 'aws-cdk-lib/aws-ses';
import * as sns from 'aws-cdk-lib/aws-sns';
import * as subscriptions from 'aws-cdk-lib/aws-sns-subscriptions';
import * as sqs from 'aws-cdk-lib/aws-sqs';
import type { Construct } from 'constructs';
import { alarmOnErrors } from './alarms';
import { goFunction } from './go-code';
import { createMailProbe } from './mail-probe';
import {
  ACTIVATOR_FUNCTION_NAME,
  ENVELOPE_PREFIX,
  INBOUND_DLQ_NAME,
  INBOUND_QUEUE_NAME,
  INBOUND_TOPIC_NAME,
  INGEST_FUNCTION_NAME,
  OUTBOUND_PREFIX,
  RAW_MAIL_PREFIX,
  RECEIPT_RULE_NAME,
  RECEIPT_RULE_SET_NAME,
} from './names';

const INGEST_TIMEOUT = Duration.seconds(60);
/** Up to 40 MB messages are parsed in memory (review of #37). */
const INGEST_MEMORY_MB = 1024;
/** The account's Lambda concurrency quota is low until raised (#3). */
const MAX_INGEST_CONCURRENCY = 2;
const BATCH_SIZE = 10;
const MAX_RECEIVES = 5;
/** SQS maximum, so an outage of up to two weeks loses no mail. */
const QUEUE_RETENTION = Duration.days(14);
/** AWS recommends at least six times the function timeout. */
const VISIBILITY_TIMEOUT = Duration.seconds(INGEST_TIMEOUT.toSeconds() * 6);

export interface InboundStackProps extends StackProps {
  readonly table: dynamodb.ITable;
  readonly bucket: s3.IBucket;
  readonly alarmTopic: sns.ITopic;
  /** Where ingest puts automatic replies (#23), as the send API does. */
  readonly outboundQueue: sqs.IQueue;
  /** Events of new mail, for the notifier (#28). */
  readonly noticesQueue: sqs.IQueue;
  /** The platform's own address, which the mail probe sends from; without it there is no probe. */
  readonly probeFrom?: string;
}

/**
 * Inbound mail (architecture section 4): SES receipt rule -> S3 (raw) + SNS
 * -> SQS (+ DLQ) -> ingest Lambda. One rule serves every hosted domain;
 * ingest decides what is ours. The rule set is activated by a custom resource
 * that refuses to replace another workload's rule set (ADR-012).
 */
export class InboundStack extends Stack {
  constructor(scope: Construct, id: string, props: InboundStackProps) {
    super(scope, id, props);
    const topic = this.createTopic();
    const { queue, dlq } = this.createQueues(topic);
    this.createIngest(queue, props);
    this.createReceiptRules(topic, props.bucket);
    this.createDlqAlarm(dlq, props.alarmTopic);
    if (props.probeFrom) {
      createMailProbe(this, { alarmTopic: props.alarmTopic, from: props.probeFrom });
    }
  }

  private createTopic(): sns.Topic {
    const topic = new sns.Topic(this, 'InboundTopic', { topicName: INBOUND_TOPIC_NAME });
    topic.addToResourcePolicy(
      new iam.PolicyStatement({
        sid: 'AllowSesReceiptRule',
        principals: [new iam.ServicePrincipal('ses.amazonaws.com')],
        actions: ['sns:Publish'],
        resources: [topic.topicArn],
        conditions: {
          StringEquals: { 'aws:SourceAccount': this.account },
          ArnLike: { 'aws:SourceArn': this.ruleArnPattern() },
        },
      }),
    );
    return topic;
  }

  private createQueues(topic: sns.Topic): { queue: sqs.Queue; dlq: sqs.Queue } {
    const dlq = new sqs.Queue(this, 'InboundDLQ', {
      queueName: INBOUND_DLQ_NAME,
      retentionPeriod: QUEUE_RETENTION,
      encryption: sqs.QueueEncryption.SQS_MANAGED,
      enforceSSL: true,
    });
    const queue = new sqs.Queue(this, 'InboundQueue', {
      queueName: INBOUND_QUEUE_NAME,
      retentionPeriod: QUEUE_RETENTION,
      visibilityTimeout: VISIBILITY_TIMEOUT,
      encryption: sqs.QueueEncryption.SQS_MANAGED,
      enforceSSL: true,
      deadLetterQueue: { queue: dlq, maxReceiveCount: MAX_RECEIVES },
    });
    topic.addSubscription(new subscriptions.SqsSubscription(queue, { rawMessageDelivery: true }));
    return { queue, dlq };
  }

  private createIngest(queue: sqs.Queue, props: InboundStackProps): void {
    const fn = goFunction(this, 'IngestFunction', INGEST_FUNCTION_NAME, 'ingest', {
      description: 'Stores inbound mail from SES receipt notifications',
      memorySize: INGEST_MEMORY_MB,
      timeout: INGEST_TIMEOUT,
      environment: {
        TABLE_NAME: props.table.tableName,
        BUCKET_NAME: props.bucket.bucketName,
        OUTBOUND_QUEUE_URL: props.outboundQueue.queueUrl,
        NOTICE_QUEUE_URL: props.noticesQueue.queueUrl,
      },
    });
    const raw = `${RAW_MAIL_PREFIX}*`;
    props.table.grantReadWriteData(fn);
    props.bucket.grantRead(fn, raw);
    props.bucket.grantDelete(fn, raw);
    props.bucket.grantPut(fn, 'parsed/*');
    fn.addToRolePolicy(
      new iam.PolicyStatement({
        actions: ['s3:PutObjectTagging', 's3:DeleteObjectTagging'],
        resources: [props.bucket.arnForObjects(raw)],
      }),
    );
    fn.addToRolePolicy(
      new iam.PolicyStatement({
        actions: ['ses:SendBounce'],
        resources: [this.formatArn({ service: 'ses', resource: 'identity', resourceName: '*' })],
      }),
    );
    // Automatic replies (#23): into the outbox, as the send API puts mail; the sender checks every job again.
    fn.addToRolePolicy(
      new iam.PolicyStatement({
        actions: ['s3:PutObject'],
        resources: [props.bucket.arnForObjects(`${OUTBOUND_PREFIX}*`), props.bucket.arnForObjects(`${ENVELOPE_PREFIX}*`)],
      }),
    );
    fn.addToRolePolicy(new iam.PolicyStatement({ actions: ['sqs:SendMessage'], resources: [props.outboundQueue.queueArn, props.noticesQueue.queueArn] }));
    alarmOnErrors(this, fn, INGEST_FUNCTION_NAME, props.alarmTopic, 'inbound mail waits in the queue');
    fn.addEventSource(
      new SqsEventSource(queue, {
        batchSize: BATCH_SIZE,
        reportBatchItemFailures: true,
        maxConcurrency: MAX_INGEST_CONCURRENCY,
      }),
    );
  }

  private createReceiptRules(topic: sns.Topic, bucket: s3.IBucket): void {
    const ruleSet = new ses.CfnReceiptRuleSet(this, 'RuleSet', { ruleSetName: RECEIPT_RULE_SET_NAME });
    const rule = new ses.CfnReceiptRule(this, 'StoreRule', {
      ruleSetName: RECEIPT_RULE_SET_NAME,
      rule: {
        name: RECEIPT_RULE_NAME,
        enabled: true,
        scanEnabled: true,
        tlsPolicy: 'Optional',
        actions: [{ s3Action: { bucketName: bucket.bucketName, objectKeyPrefix: RAW_MAIL_PREFIX, topicArn: topic.topicArn } }],
      },
    });
    rule.node.addDependency(ruleSet);
    rule.node.addDependency(topic); // SES checks it may publish when the rule is created

    const activator = goFunction(this, 'RuleSetActivator', ACTIVATOR_FUNCTION_NAME, 'ruleset-activator', {
      description: 'Activates the receipt rule set (custom resource)',
      memorySize: 128,
      timeout: Duration.seconds(30),
    });
    activator.addToRolePolicy(
      new iam.PolicyStatement({
        actions: ['ses:DescribeActiveReceiptRuleSet', 'ses:SetActiveReceiptRuleSet'],
        resources: ['*'], // these actions have no resource-level permissions
      }),
    );
    const active = new CustomResource(this, 'ActiveRuleSet', {
      serviceToken: activator.functionArn,
      resourceType: 'Custom::ActiveReceiptRuleSet',
      properties: { RuleSetName: RECEIPT_RULE_SET_NAME },
    });
    active.node.addDependency(rule);
  }

  private createDlqAlarm(dlq: sqs.Queue, alarmTopic: sns.ITopic): void {
    const alarm = new cloudwatch.Alarm(this, 'DlqAlarm', {
      alarmName: `${INBOUND_DLQ_NAME}-not-empty`,
      alarmDescription: 'Inbound mail failed 5 times. Check the ingest logs, fix, then redrive the DLQ.',
      metric: dlq.metricApproximateNumberOfMessagesVisible({ period: Duration.minutes(5), statistic: 'Maximum' }),
      threshold: 1,
      evaluationPeriods: 1,
      comparisonOperator: cloudwatch.ComparisonOperator.GREATER_THAN_OR_EQUAL_TO_THRESHOLD,
      treatMissingData: cloudwatch.TreatMissingData.NOT_BREACHING,
    });
    alarm.addAlarmAction(new cloudwatchActions.SnsAction(alarmTopic));
  }

  private ruleArnPattern(): string {
    return this.formatArn({
      service: 'ses',
      resource: 'receipt-rule-set',
      resourceName: `${RECEIPT_RULE_SET_NAME}:receipt-rule/*`,
    });
  }
}
