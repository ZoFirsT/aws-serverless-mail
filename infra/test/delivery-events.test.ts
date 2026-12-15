import { App, Stack } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as sns from 'aws-cdk-lib/aws-sns';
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
  return Template.fromStack(new OutboundStack(app, 'TestOutbound', { env: ENV, table, bucket, alarmTopic }));
}

type Statement = { Action: string | string[]; Resource: unknown; Condition?: Record<string, Record<string, unknown>> };

function eventsStatements(template: Template): Statement[] {
  return Object.values(template.findResources('AWS::IAM::Policy'))
    .filter((p) => JSON.stringify(p.Properties.Roles).includes('EventsFunction'))
    .flatMap((p) => p.Properties.PolicyDocument.Statement as Statement[]);
}

function actions(s: Statement): string[] {
  return Array.isArray(s.Action) ? s.Action : [s.Action];
}

describe('delivery events (#20)', () => {
  it('publishes the configuration set\'s delivery events to the default event bus', () => {
    const template = synth();

    template.hasResourceProperties('AWS::SES::ConfigurationSetEventDestination', {
      ConfigurationSetName: { Ref: Match.stringLikeRegexp('^ConfigurationSet') },
      EventDestination: Match.objectLike({
        Enabled: true,
        MatchingEventTypes: Match.arrayEquals(['send', 'reject', 'bounce', 'complaint', 'delivery', 'deliveryDelay']),
        EventBridgeDestination: {
          EventBusArn: { 'Fn::Join': ['', ['arn:', { Ref: 'AWS::Partition' }, ':events:ap-southeast-1:123456789012:event-bus/default']] },
        },
      }),
    });
  });

  it('routes only SES events of this configuration set to the events queue', () => {
    const template = synth();

    template.hasResourceProperties('AWS::Events::Rule', {
      Name: 'aws-serverless-mail-ses-events',
      EventPattern: {
        source: ['aws.ses'],
        detail: { mail: { tags: { 'ses:configuration-set': ['aws-serverless-mail'] } } },
      },
      Targets: [Match.objectLike({ Arn: { 'Fn::GetAtt': [Match.stringLikeRegexp('^DeliveryEventsQueue'), 'Arn'] } })],
    });
    const policies = Object.values(template.findResources('AWS::SQS::QueuePolicy')).map((p) => JSON.stringify(p.Properties.PolicyDocument));
    const eventsSend = policies.filter((p) => p.includes('events.amazonaws.com'));
    expect(eventsSend).toHaveLength(1);
    expect(eventsSend[0]).toContain('aws:SourceArn');
  });

  it('retries an event for an hour before dead-lettering it, and alarms on the dead-letter queue', () => {
    const template = synth();

    template.hasResourceProperties('AWS::SQS::Queue', {
      QueueName: 'aws-serverless-mail-ses-events',
      VisibilityTimeout: 360,
      SqsManagedSseEnabled: true,
      RedrivePolicy: Match.objectLike({ maxReceiveCount: 10 }),
    });
    template.hasResourceProperties('AWS::SQS::Queue', { QueueName: 'aws-serverless-mail-ses-events-dlq', SqsManagedSseEnabled: true });
    template.hasResourceProperties('AWS::CloudWatch::Alarm', {
      AlarmName: 'aws-serverless-mail-ses-events-dlq-not-empty',
      MetricName: 'ApproximateNumberOfMessagesVisible',
      Threshold: 1,
    });
    template.hasResourceProperties('AWS::Lambda::EventSourceMapping', {
      FunctionName: { Ref: Match.stringLikeRegexp('^DeliveryEventsFunction') },
      BatchSize: 10,
      FunctionResponseTypes: ['ReportBatchItemFailures'],
      ScalingConfig: { MaximumConcurrency: 2 },
    });
  });

  it('runs the events function with the table, bucket and alarm topic', () => {
    synth().hasResourceProperties('AWS::Lambda::Function', {
      FunctionName: 'aws-serverless-mail-events',
      Environment: {
        Variables: {
          TABLE_NAME: Match.anyValue(),
          BUCKET_NAME: Match.anyValue(),
          ALARM_TOPIC_ARN: Match.anyValue(),
        },
      },
    });
  });

  it('lets the events function write only what it needs, each limited by partition', () => {
    const statements = eventsStatements(synth());
    const byKeys = (x: { keys: unknown }, y: { keys: unknown }) => JSON.stringify(x.keys).localeCompare(JSON.stringify(y.keys));
    const writes = statements
      .filter((s) => s.Condition?.['ForAllValues:StringLike'] !== undefined)
      .map((s) => ({
        actions: actions(s).sort(),
        keys: s.Condition?.['ForAllValues:StringLike']?.['dynamodb:LeadingKeys'],
        attributes: s.Condition?.['ForAllValues:StringEquals']?.['dynamodb:Attributes'],
      }))
      .sort(byKeys);

    expect(writes).toEqual(
      [
      // A suspension changes the domain's status and nothing else.
      { actions: ['dynamodb:UpdateItem'], keys: ['DOM#*'], attributes: ['PK', 'SK', 'status'] },
      { actions: ['dynamodb:PutItem', 'dynamodb:UpdateItem'], keys: ['USR#*'], attributes: undefined },
      { actions: ['dynamodb:PutItem'], keys: ['AUD#*'], attributes: undefined },
      { actions: ['dynamodb:PutItem'], keys: ['EVT#*'], attributes: undefined },
      { actions: ['dynamodb:UpdateItem'], keys: ['EVC#*'], attributes: undefined },
      { actions: ['dynamodb:UpdateItem'], keys: ['MID#*', 'BLOB#*'], attributes: undefined },
      ].sort(byKeys),
    );
    const domain = statements.find((s) => JSON.stringify(s.Condition ?? {}).includes('DOM#'));
    expect(domain?.Condition?.['StringEqualsIfExists']).toEqual({ 'dynamodb:ReturnValues': ['NONE', 'UPDATED_OLD', 'UPDATED_NEW'] });
    const unscoped = statements.filter((s) => s.Condition === undefined).flatMap(actions);
    expect(unscoped.filter((a) => a.startsWith('dynamodb:')).sort()).toEqual(['dynamodb:BatchGetItem', 'dynamodb:GetItem', 'dynamodb:Query']);
  });

  it('lets the events function store reports, publish to the alarm topic, and nothing else', () => {
    const statements = eventsStatements(synth());
    const s3 = statements.filter((s) => actions(s).some((a) => a.startsWith('s3:')));
    const others = statements
      .flatMap(actions)
      .filter((a) => !a.startsWith('dynamodb:') && !a.startsWith('s3:') && !a.startsWith('sqs:'));

    expect(s3.map(actions)).toEqual([['s3:PutObject']]);
    const put = JSON.stringify(s3[0]?.Resource);
    expect([put.includes('/dsn/*'), put.includes('/parsed/*'), put.includes('/outbound/*')]).toEqual([true, true, false]);
    expect(others).toEqual(['sns:Publish']);
  });
});
