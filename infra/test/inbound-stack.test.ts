import { App, Stack } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as sns from 'aws-cdk-lib/aws-sns';
import * as sqs from 'aws-cdk-lib/aws-sqs';
import { describe, expect, it } from 'vitest';
import { InboundStack } from '../lib/inbound-stack';

const ENV = { account: '123456789012', region: 'ap-southeast-1' };

function synth(probeFrom: string | undefined = 'no-reply@example.net'): Template {
  // Skip Go bundling in unit tests; `cdk synth` bundles for real.
  const app = new App({ context: { 'aws:cdk:bundling-stacks': [] } });
  const support = new Stack(app, 'Support', { env: ENV });
  const table = new dynamodb.Table(support, 'Table', {
    tableName: 'aws-serverless-mail-data',
    partitionKey: { name: 'PK', type: dynamodb.AttributeType.STRING },
  });
  const bucket = new s3.Bucket(support, 'Bucket', { bucketName: 'aws-serverless-mail-store-123456789012-ap-southeast-1' });
  const alarmTopic = new sns.Topic(support, 'Alarms');
  const outboundQueue = new sqs.Queue(support, 'Outbound', { queueName: 'aws-serverless-mail-outbound' });
  const noticesQueue = new sqs.Queue(support, 'Notices', { queueName: 'aws-serverless-mail-notices' });
  return Template.fromStack(
    new InboundStack(app, 'TestInbound', { env: ENV, table, bucket, alarmTopic, outboundQueue, noticesQueue, probeFrom }),
  );
}

type Statement = { Action: string | string[]; Resource: unknown; Condition?: unknown };

function policyStatements(template: Template, roleLogicalIdPrefix: string): Statement[] {
  return Object.values(template.findResources('AWS::IAM::Policy'))
    .filter((p) => JSON.stringify(p.Properties.Roles).includes(roleLogicalIdPrefix))
    .flatMap((p) => p.Properties.PolicyDocument.Statement as Statement[]);
}

function actions(s: Statement): string[] {
  return Array.isArray(s.Action) ? s.Action : [s.Action];
}

describe('InboundStack messaging', () => {
  it('has an SNS topic that only this account’s receipt rule set may publish to', () => {
    const template = synth();

    template.hasResourceProperties('AWS::SNS::Topic', { TopicName: 'aws-serverless-mail-inbound' });
    template.hasResourceProperties('AWS::SNS::TopicPolicy', {
      PolicyDocument: {
        Statement: Match.arrayWith([
          Match.objectLike({
            Effect: 'Allow',
            Principal: { Service: 'ses.amazonaws.com' },
            Action: 'sns:Publish',
            Condition: Match.objectLike({ StringEquals: { 'aws:SourceAccount': '123456789012' } }),
          }),
        ]),
      },
    });
  });

  it('queues notifications for 14 days with a dead-letter queue after 5 receives', () => {
    const template = synth();

    template.hasResourceProperties('AWS::SQS::Queue', {
      QueueName: 'aws-serverless-mail-inbound',
      VisibilityTimeout: 360,
      MessageRetentionPeriod: 1209600,
      SqsManagedSseEnabled: true,
      RedrivePolicy: Match.objectLike({ maxReceiveCount: 5 }),
    });
    template.hasResourceProperties('AWS::SQS::Queue', {
      QueueName: 'aws-serverless-mail-inbound-dlq',
      MessageRetentionPeriod: 1209600,
    });
  });

  it('subscribes the queue with raw message delivery', () => {
    synth().hasResourceProperties('AWS::SNS::Subscription', { Protocol: 'sqs', RawMessageDelivery: true });
  });
});

describe('InboundStack ingest Lambda', () => {
  it('is a Go arm64 function configured with the table and bucket', () => {
    synth().hasResourceProperties('AWS::Lambda::Function', {
      FunctionName: 'aws-serverless-mail-ingest',
      Runtime: 'provided.al2023',
      Architectures: ['arm64'],
      Handler: 'bootstrap',
      MemorySize: 1024,
      Timeout: 60,
      Environment: {
        Variables: Match.objectLike({
          TABLE_NAME: Match.anyValue(),
          BUCKET_NAME: Match.anyValue(),
          // Automatic replies go through the outbox (#23); they have their own daily limit.
          OUTBOUND_QUEUE_URL: Match.anyValue(),
          NOTICE_QUEUE_URL: Match.anyValue(),
        }),
      },
    });
  });

  it('reads batches of 10 with partial batch failures and at most 2 concurrent invocations', () => {
    synth().hasResourceProperties('AWS::Lambda::EventSourceMapping', {
      BatchSize: 10,
      FunctionResponseTypes: ['ReportBatchItemFailures'],
      ScalingConfig: { MaximumConcurrency: 2 },
    });
  });

  it('touches S3 objects only under inbound/ and parsed/, and writes only to the outbox and envelopes', () => {
    const statements = policyStatements(synth(), 'IngestFunction');

    const s3Statements = statements.filter((s) => actions(s).some((a) => a.startsWith('s3:')));
    expect(s3Statements.length).toBeGreaterThan(0);
    for (const s of s3Statements) {
      const resource = JSON.stringify(s.Resource);
      if (resource.includes('/outbound/') || resource.includes('/envelopes/')) {
        expect(actions(s)).toEqual(['s3:PutObject']);
        expect(resource).not.toMatch(/\/(inbound|parsed)\//);
        continue;
      }
      expect(resource).toMatch(/\/(inbound|parsed)\/\*/);
    }
    const outbox = s3Statements.find((s) => JSON.stringify(s.Resource).includes('/outbound/'));
    expect(JSON.stringify(outbox?.Resource)).toContain('/envelopes/*');
    const send = statements.find((s) => actions(s).includes('sqs:SendMessage'));
    expect(JSON.stringify(send?.Resource)).toMatch(/Outbound.*Notices/);
    const all = statements.flatMap(actions);
    for (const action of ['s3:PutObjectTagging', 's3:DeleteObjectTagging', 'ses:SendBounce']) {
      expect(all).toContain(action);
    }
  });

  it('keeps 14 days of logs', () => {
    synth().hasResourceProperties('AWS::Logs::LogGroup', {
      LogGroupName: '/aws/lambda/aws-serverless-mail-ingest',
      RetentionInDays: 14,
    });
  });
});

describe('InboundStack receipt rules', () => {
  it('has one rule for every domain that scans and stores to S3 with a notification', () => {
    const template = synth();

    template.hasResourceProperties('AWS::SES::ReceiptRuleSet', { RuleSetName: 'aws-serverless-mail-inbound' });
    template.hasResourceProperties('AWS::SES::ReceiptRule', {
      RuleSetName: 'aws-serverless-mail-inbound',
      Rule: Match.objectLike({
        Enabled: true,
        ScanEnabled: true,
        Recipients: Match.absent(),
        Actions: [{ S3Action: Match.objectLike({ ObjectKeyPrefix: 'inbound/', TopicArn: Match.anyValue() }) }],
      }),
    });
  });

  it('activates the rule set through the Go custom resource', () => {
    const template = synth();

    template.hasResourceProperties('Custom::ActiveReceiptRuleSet', { RuleSetName: 'aws-serverless-mail-inbound' });
    template.hasResourceProperties('AWS::Lambda::Function', {
      FunctionName: 'aws-serverless-mail-ruleset-activator',
      Runtime: 'provided.al2023',
    });
    const activator = policyStatements(template, 'RuleSetActivator').flatMap(actions);
    expect(activator.sort()).toEqual(['ses:DescribeActiveReceiptRuleSet', 'ses:SetActiveReceiptRuleSet']);
  });

  it('alarms when anything reaches the dead-letter queue', () => {
    synth().hasResourceProperties('AWS::CloudWatch::Alarm', {
      MetricName: 'ApproximateNumberOfMessagesVisible',
      Namespace: 'AWS/SQS',
      Threshold: 1,
      ComparisonOperator: 'GreaterThanOrEqualToThreshold',
      AlarmActions: Match.anyValue(),
    });
  });
});

describe('mail probe (#114)', () => {
  it('sends a message every hour, half-way through it', () => {
    const template = synth();

    template.hasResourceProperties('AWS::Lambda::Function', {
      FunctionName: 'aws-serverless-mail-mail-prober',
      Environment: { Variables: { PROBE_FROM: 'no-reply@example.net' } },
    });
    template.hasResourceProperties('AWS::Events::Rule', {
      Name: 'aws-serverless-mail-mail-prober',
      ScheduleExpression: 'cron(30 * * * ? *)',
      State: 'ENABLED',
    });
  });

  it('may do nothing but send as the platform address', () => {
    expect(policyStatements(synth(), 'MailProberFunction')).toEqual([
      expect.objectContaining({
        Action: 'ses:SendEmail',
        Condition: { StringEquals: { 'ses:FromAddress': 'no-reply@example.net' } },
      }),
    ]);
  });

  it('alarms when no probe has arrived for 3 hours, also when nothing is reported at all', () => {
    synth().hasResourceProperties('AWS::CloudWatch::Alarm', {
      AlarmName: 'aws-serverless-mail-mail-stopped',
      Namespace: 'aws-serverless-mail',
      MetricName: 'ProbesReceived',
      Dimensions: [{ Name: 'Service', Value: 'Ingest' }],
      Statistic: 'Sum',
      Period: 3600,
      EvaluationPeriods: 3,
      Threshold: 1,
      ComparisonOperator: 'LessThanThreshold',
      TreatMissingData: 'breaching',
      AlarmActions: Match.anyValue(),
      OKActions: Match.anyValue(),
    });
  });

  it('is left out without a platform address to send from', () => {
    // An empty string: undefined would take the default.
    const template = synth('');

    expect(Object.keys(template.findResources('AWS::Events::Rule'))).toEqual([]);
    expect(JSON.stringify(template.findResources('AWS::CloudWatch::Alarm'))).not.toContain('ProbesReceived');
  });
});
