import { App, Stack } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as sns from 'aws-cdk-lib/aws-sns';
import * as sqs from 'aws-cdk-lib/aws-sqs';
import { describe, expect, it } from 'vitest';
import { OutboundStack } from '../lib/outbound-stack';

const ENV = { account: '123456789012', region: 'ap-southeast-1' };

function synth(): Template {
  // Skip Go bundling in unit tests; `cdk synth` bundles for real.
  const app = new App({ context: { 'aws:cdk:bundling-stacks': [] } });
  const support = new Stack(app, 'Support', { env: ENV });
  const table = new dynamodb.Table(support, 'Table', {
    tableName: 'aws-serverless-mail-data',
    partitionKey: { name: 'PK', type: dynamodb.AttributeType.STRING },
  });
  const bucket = new s3.Bucket(support, 'Bucket', { bucketName: 'aws-serverless-mail-store-123456789012-ap-southeast-1' });
  const alarmTopic = new sns.Topic(support, 'Alarms');
  const noticesQueue = new sqs.Queue(support, 'Notices', { queueName: 'aws-serverless-mail-notices' });
  return Template.fromStack(new OutboundStack(app, 'TestOutbound', { env: ENV, table, bucket, alarmTopic, noticesQueue }));
}

type Statement = { Action: string | string[]; Resource: unknown; Condition?: unknown };

function senderStatements(template: Template): Statement[] {
  return Object.values(template.findResources('AWS::IAM::Policy'))
    .filter((p) => JSON.stringify(p.Properties.Roles).includes('SenderFunction'))
    .flatMap((p) => p.Properties.PolicyDocument.Statement as Statement[]);
}

function actions(s: Statement): string[] {
  return Array.isArray(s.Action) ? s.Action : [s.Action];
}

describe('OutboundStack', () => {
  it('queues messages for 14 days, encrypted and over TLS only, with a dead-letter queue after 5 receives', () => {
    const template = synth();

    template.hasResourceProperties('AWS::SQS::Queue', {
      QueueName: 'aws-serverless-mail-outbound',
      MessageRetentionPeriod: 1209600,
      VisibilityTimeout: 360,
      SqsManagedSseEnabled: true,
      RedrivePolicy: Match.objectLike({ maxReceiveCount: 5 }),
    });
    template.hasResourceProperties('AWS::SQS::Queue', { QueueName: 'aws-serverless-mail-outbound-dlq', SqsManagedSseEnabled: true });
    const queueIds = Object.keys(template.findResources('AWS::SQS::Queue', { Properties: { QueueName: Match.stringLikeRegexp('-outbound') } }));
    expect(queueIds).toHaveLength(2);
    for (const id of queueIds) {
      template.hasResourceProperties('AWS::SQS::QueuePolicy', {
        Queues: [{ Ref: id }],
        PolicyDocument: {
          Statement: Match.arrayWith([Match.objectLike({ Effect: 'Deny', Condition: { Bool: { 'aws:SecureTransport': 'false' } } })]),
        },
      });
    }
  });

  it('alarms when mail is dead-lettered or stuck, and when the platform\'s bounce or complaint rate climbs', () => {
    const template = synth();
    const alarms = Object.values(template.findResources('AWS::CloudWatch::Alarm'))
      .map((a) => a.Properties)
      .filter((a) => !String(a.AlarmName).includes('ses-events'));
    const byName = Object.fromEntries(alarms.map((a) => [a.AlarmName as string, a]));

    expect(Object.keys(byName).sort()).toEqual([
      'aws-serverless-mail-bounce-rate',
      'aws-serverless-mail-complaint-rate',
      'aws-serverless-mail-events-errors',
      'aws-serverless-mail-outbound-dlq-not-empty',
      'aws-serverless-mail-outbound-stuck',
      'aws-serverless-mail-sender-errors',
    ]);
    expect(byName['aws-serverless-mail-outbound-dlq-not-empty']).toMatchObject({ MetricName: 'ApproximateNumberOfMessagesVisible', Threshold: 1, Period: 300 });
    expect(byName['aws-serverless-mail-outbound-stuck']).toMatchObject({ MetricName: 'ApproximateAgeOfOldestMessage', Threshold: 900 });
    expect(byName['aws-serverless-mail-bounce-rate']).toMatchObject({
      Namespace: 'AWS/SES',
      MetricName: 'Reputation.BounceRate',
      Dimensions: [{ Name: 'ses:configuration-set', Value: 'aws-serverless-mail' }],
      Threshold: 0.04,
    });
    expect(byName['aws-serverless-mail-complaint-rate']).toMatchObject({ MetricName: 'Reputation.ComplaintRate', Threshold: 0.0008 });
    for (const alarm of alarms) {
      expect(alarm.ComparisonOperator).toBe('GreaterThanOrEqualToThreshold');
      expect(alarm.AlarmActions).toHaveLength(1);
    }
  });

  it('has its own SES configuration set with reputation metrics, which the sender waits for', () => {
    const template = synth();

    template.hasResourceProperties('AWS::SES::ConfigurationSet', {
      Name: 'aws-serverless-mail',
      ReputationOptions: { ReputationMetricsEnabled: true },
      SendingOptions: { SendingEnabled: true },
    });
    const [setId] = Object.keys(template.findResources('AWS::SES::ConfigurationSet'));
    const mapping = Object.values(template.findResources('AWS::Lambda::EventSourceMapping'))[0];
    expect(mapping?.DependsOn).toContain(setId);
  });

  it('runs the sender from the queue in batches of 5, reporting failed jobs, at bounded concurrency', () => {
    const template = synth();

    template.hasResourceProperties('AWS::Lambda::Function', {
      FunctionName: 'aws-serverless-mail-sender',
      Timeout: 60,
      Environment: {
        Variables: Match.objectLike({
          CONFIGURATION_SET: 'aws-serverless-mail',
          TABLE_NAME: Match.anyValue(),
          BUCKET_NAME: Match.anyValue(),
          OUTBOUND_QUEUE_URL: { Ref: Match.stringLikeRegexp('^OutboundQueue') },
          NOTICE_QUEUE_URL: Match.anyValue(),
          // The sender gives up on the same receive as the queue.
          MAX_RECEIVES: '5',
        }),
      },
    });
    template.hasResourceProperties('AWS::Lambda::EventSourceMapping', {
      BatchSize: 5,
      FunctionResponseTypes: ['ReportBatchItemFailures'],
      ScalingConfig: { MaximumConcurrency: 2 },
    });
  });

  it('lets the sender read the outbox and envelopes, save parsed messages, reports and replies or forwards, and nothing else in the bucket', () => {
    const statements = senderStatements(synth());
    const s3 = statements.filter((s) => actions(s).some((a) => a.startsWith('s3:')));

    expect(s3.map((s) => actions(s)).sort()).toEqual([['s3:GetObject'], ['s3:PutObject'], ['s3:PutObject']]);
    const get = JSON.stringify(s3.find((s) => actions(s)[0] === 's3:GetObject')?.Resource);
    expect([get.includes('/outbound/*'), get.includes('/envelopes/*')]).toEqual([true, true]);
    const put = JSON.stringify(s3.filter((s) => actions(s)[0] === 's3:PutObject').map((s) => s.Resource));
    const prefixes = [...put.matchAll(/\/([a-z]+)\/\*/g)].map((m) => m[1]).sort();
    expect(prefixes).toEqual(['dsn', 'envelopes', 'outbound', 'parsed']);
  });

  it('queues automatic replies and forwards of local mail on its own queue, and events for the notifier, and no more (#114, #28)', () => {
    const send = senderStatements(synth()).filter((s) => actions(s).includes('sqs:SendMessage'));

    expect(send).toHaveLength(1);
    expect(actions(send[0]!)).toEqual(['sqs:SendMessage']);
    expect(send[0]!.Resource).toEqual([
      { 'Fn::GetAtt': [expect.stringMatching(/^OutboundQueue[0-9A-F]+$/), 'Arn'] },
      { 'Fn::ImportValue': expect.stringMatching(/^Support:ExportsOutputFnGetAttNotices[0-9A-F]+Arn/) },
    ]);
  });

  it('writes only deliveries, its SES marker and reply or forward limits in the table, each limited by partition', () => {
    const statements = senderStatements(synth());
    const writes = statements
      .filter((s) => s.Condition !== undefined)
      .map((s) => ({
        actions: actions(s).sort(),
        keys: (s.Condition as Record<string, Record<string, unknown>>)['ForAllValues:StringLike']?.['dynamodb:LeadingKeys'],
      }))
      .sort((x, y) => JSON.stringify(x).localeCompare(JSON.stringify(y)));

    const want = [
      { actions: ['dynamodb:PutItem', 'dynamodb:UpdateItem'], keys: ['USR#*'] },
      { actions: ['dynamodb:PutItem'], keys: ['SNT#*'] },
      { actions: ['dynamodb:UpdateItem'], keys: ['MID#*', 'BLOB#*'] },
      // One reply per sender and one forward per message (#23, #114).
      { actions: ['dynamodb:PutItem', 'dynamodb:UpdateItem'], keys: ['VAC#*', 'FWD#*'] },
      // Daily counts of replies and forwards.
      { actions: ['dynamodb:UpdateItem'], keys: ['ARC#*', 'FWC#*'] },
    ].sort((x, y) => JSON.stringify(x).localeCompare(JSON.stringify(y)));
    expect(writes).toEqual(want);
    const unscoped = statements.filter((s) => s.Condition === undefined).flatMap(actions);
    expect(unscoped.filter((a) => a.startsWith('dynamodb:')).sort()).toEqual(['dynamodb:BatchGetItem', 'dynamodb:GetItem', 'dynamodb:Query']);
  });

  it('sends only through SES (API v2 raw sends), on this account\'s identities and the configuration set', () => {
    const ses = senderStatements(synth()).filter((s) => actions(s).some((a) => a.startsWith('ses:')));

    expect(ses).toHaveLength(1);
    expect(actions(ses[0]!).sort()).toEqual(['ses:SendEmail', 'ses:SendRawEmail']);
    expect(ses[0]!.Resource).toEqual([
      { 'Fn::Join': ['', ['arn:', { Ref: 'AWS::Partition' }, ':ses:ap-southeast-1:123456789012:identity/*']] },
      { 'Fn::Join': ['', ['arn:', { Ref: 'AWS::Partition' }, ':ses:ap-southeast-1:123456789012:configuration-set/aws-serverless-mail']] },
    ]);
  });
});
