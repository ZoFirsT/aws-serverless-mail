import { App, Stack } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as sns from 'aws-cdk-lib/aws-sns';
import { describe, expect, it } from 'vitest';
import { NotificationsStack } from '../lib/notifications-stack';

const ENV = { account: '123456789012', region: 'ap-southeast-1' };
const KEY_NAME = '/mail/aws-serverless-mail/vapid-private-key';

function synth(): Template {
  // Skip Go bundling in unit tests; `cdk synth` bundles for real.
  const app = new App({ context: { 'aws:cdk:bundling-stacks': [] } });
  const support = new Stack(app, 'Support', { env: ENV });
  const table = new dynamodb.Table(support, 'Table', {
    tableName: 'aws-serverless-mail-data',
    partitionKey: { name: 'PK', type: dynamodb.AttributeType.STRING },
  });
  const alarmTopic = new sns.Topic(support, 'Alarms');
  return Template.fromStack(
    new NotificationsStack(app, 'TestNotifications', { env: ENV, table, alarmTopic, contact: 'https://webmail.example.net' }),
  );
}

type Statement = { Action: string | string[]; Resource: unknown; Condition?: Record<string, Record<string, unknown>> };

function statementsOf(template: Template, role: string): Statement[] {
  return Object.values(template.findResources('AWS::IAM::Policy'))
    .filter((p) => JSON.stringify(p.Properties.Roles).includes(role))
    .flatMap((p) => p.Properties.PolicyDocument.Statement as Statement[]);
}

const actionsOf = (s: Statement): string[] => [s.Action].flat();

describe('NotificationsStack', () => {
  it('queues events for an hour, as late news is no news, then sets failed ones aside for a day', () => {
    const template = synth();

    template.hasResourceProperties('AWS::SQS::Queue', {
      QueueName: 'aws-serverless-mail-notices',
      MessageRetentionPeriod: 3600,
      VisibilityTimeout: 360,
      SqsManagedSseEnabled: true,
      RedrivePolicy: Match.objectLike({ maxReceiveCount: 3 }),
    });
    template.hasResourceProperties('AWS::SQS::Queue', {
      QueueName: 'aws-serverless-mail-notices-dlq',
      MessageRetentionPeriod: 86400,
      SqsManagedSseEnabled: true,
    });
    template.resourcePropertiesCountIs(
      'AWS::SQS::QueuePolicy',
      { PolicyDocument: { Statement: Match.arrayWith([Match.objectLike({ Effect: 'Deny', Condition: { Bool: { 'aws:SecureTransport': 'false' } } })]) } },
      2,
    );
  });

  it('runs the notifier from the queue, once the key exists', () => {
    const template = synth();

    template.hasResource('AWS::Lambda::Function', {
      Properties: {
        FunctionName: 'aws-serverless-mail-notifier',
        Architectures: ['arm64'],
        Timeout: 60,
        Environment: { Variables: { TABLE_NAME: Match.anyValue(), PUSH_KEY_PARAMETER: KEY_NAME, PUSH_CONTACT: 'https://webmail.example.net' } },
      },
    });
    template.hasResource('AWS::Lambda::EventSourceMapping', {
      Properties: { BatchSize: 5, FunctionResponseTypes: ['ReportBatchItemFailures'], ScalingConfig: { MaximumConcurrency: 2 } },
      DependsOn: Match.arrayWith([Match.stringLikeRegexp('^PushKey')]),
    });
  });

  it('lets the notifier read the table and its key, and write only the list of devices', () => {
    const statements = statementsOf(synth(), 'NotifierFunction');

    const table = statements.filter((s) => actionsOf(s).some((a) => a.startsWith('dynamodb:')));
    expect(table.filter((s) => !s.Condition).flatMap(actionsOf).sort()).toEqual(['dynamodb:BatchGetItem', 'dynamodb:GetItem', 'dynamodb:Query']);
    expect(table.filter((s) => s.Condition)).toEqual([
      expect.objectContaining({
        Action: 'dynamodb:UpdateItem',
        Condition: {
          'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['PUSH#*'] },
          'ForAllValues:StringEquals': { 'dynamodb:Attributes': ['PK', 'SK', 'devices'] },
          Null: { 'dynamodb:LeadingKeys': 'false', 'dynamodb:Attributes': 'false' },
        },
      }),
    ]);
    const key = statements.filter((s) => actionsOf(s).some((a) => a.startsWith('ssm:')));
    expect(key.map(actionsOf)).toEqual([['ssm:GetParameter']]);
    expect(JSON.stringify(key[0]?.Resource)).toContain(`:parameter${KEY_NAME}"`);
    expect(statements.flatMap(actionsOf).filter((a) => /^(s3|ses):/.test(a))).toEqual([]);
  });

  it('makes the key with a custom resource that may touch nothing else, and puts no private key in the template', () => {
    const template = synth();

    template.hasResourceProperties('Custom::PushKey', { ParameterName: KEY_NAME });
    const statements = statementsOf(template, 'PushKeyFunction');
    expect(statements.flatMap(actionsOf).sort()).toEqual(['ssm:GetParameter', 'ssm:PutParameter']);
    expect(JSON.stringify(statements.map((s) => s.Resource))).toContain(`:parameter${KEY_NAME}"`);
    template.resourceCountIs('AWS::SSM::Parameter', 0);
  });

  it('alarms when events fail for good, and when the notifier crashes', () => {
    const alarms = Object.values(synth().findResources('AWS::CloudWatch::Alarm')).map((a) => a.Properties);

    expect(alarms.map((a) => a.AlarmName as string).sort()).toEqual([
      'aws-serverless-mail-notices-dlq-not-empty',
      'aws-serverless-mail-notifier-errors',
    ]);
    for (const alarm of alarms) {
      expect(alarm.AlarmActions).toHaveLength(1);
      expect(alarm.TreatMissingData).toBe('notBreaching');
    }
  });
});
