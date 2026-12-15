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
  it('queues messages for 14 days, with a dead-letter queue after 5 receives, and alarms on it', () => {
    const template = synth();

    template.hasResourceProperties('AWS::SQS::Queue', {
      QueueName: 'aws-serverless-mail-outbound',
      MessageRetentionPeriod: 1209600,
      SqsManagedSseEnabled: true,
      RedrivePolicy: Match.objectLike({ maxReceiveCount: 5 }),
    });
    template.hasResourceProperties('AWS::SQS::Queue', { QueueName: 'aws-serverless-mail-outbound-dlq' });
    template.hasResourceProperties('AWS::CloudWatch::Alarm', {
      AlarmName: 'aws-serverless-mail-outbound-dlq-not-empty',
      Threshold: 1,
    });
  });

  it('has its own SES configuration set with reputation metrics', () => {
    synth().hasResourceProperties('AWS::SES::ConfigurationSet', {
      Name: 'aws-serverless-mail',
      ReputationOptions: { ReputationMetricsEnabled: true },
      SendingOptions: { SendingEnabled: true },
    });
  });

  it('runs the sender from the queue, reporting failed jobs, at bounded concurrency', () => {
    const template = synth();

    template.hasResourceProperties('AWS::Lambda::Function', {
      FunctionName: 'aws-serverless-mail-sender',
      Environment: {
        Variables: Match.objectLike({ CONFIGURATION_SET: 'aws-serverless-mail', TABLE_NAME: Match.anyValue(), BUCKET_NAME: Match.anyValue() }),
      },
    });
    template.hasResourceProperties('AWS::Lambda::EventSourceMapping', {
      FunctionResponseTypes: ['ReportBatchItemFailures'],
      ScalingConfig: { MaximumConcurrency: 2 },
    });
  });

  it('lets the sender read the outbox, save parsed messages and send only through SES with the configuration set', () => {
    const statements = senderStatements(synth());
    const json = JSON.stringify(statements);

    expect(json).toContain('/outbound/*');
    expect(json).toContain('/parsed/*');
    const ses = statements.filter((s) => actions(s).some((a) => a.startsWith('ses:')));
    expect(ses).toHaveLength(1);
    expect(actions(ses[0]!)).toEqual(['ses:SendRawEmail']);
    const resources = JSON.stringify(ses[0]!.Resource);
    expect(resources).toContain(':identity/*');
    expect(resources).toContain(':configuration-set/aws-serverless-mail');
    // The sender deletes nothing and never writes the outbox (only the submitter does).
    expect(statements.flatMap(actions).filter((a) => a.startsWith('s3:Delete'))).toEqual([]);
    for (const s of statements.filter((st) => actions(st).some((a) => a.startsWith('s3:PutObject')))) {
      expect(JSON.stringify(s.Resource)).not.toContain('/outbound/');
    }
  });
});
