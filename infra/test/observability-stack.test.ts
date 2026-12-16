import { App, Stack } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import * as sns from 'aws-cdk-lib/aws-sns';
import { describe, expect, it } from 'vitest';
import { ObservabilityStack } from '../lib/observability-stack';

const ENV = { account: '123456789012', region: 'ap-southeast-1' };

function synth(): Template {
  const app = new App();
  const deps = new Stack(app, 'Deps', { env: ENV });
  const alarmTopic = new sns.Topic(deps, 'Topic');
  return Template.fromStack(new ObservabilityStack(app, 'TestObservability', { env: ENV, alarmTopic }));
}

describe('ObservabilityStack', () => {
  it('has one dashboard of mail flow, queues, the API and the functions', () => {
    const template = synth();

    template.resourceCountIs('AWS::CloudWatch::Dashboard', 1);
    const body = JSON.stringify(Object.values(template.findResources('AWS::CloudWatch::Dashboard'))[0]?.Properties.DashboardBody);
    for (const want of [
      'MessagesStored',
      'MessagesQueued',
      'MessagesSent',
      'Reputation.BounceRate',
      'ApproximateAgeOfOldestMessage',
      'aws-serverless-mail-outbound-dlq',
      'aws-serverless-mail-ingest',
      'ConcurrentExecutions',
    ]) {
      expect(body).toContain(want);
    }
    template.hasResourceProperties('AWS::CloudWatch::Dashboard', { DashboardName: 'aws-serverless-mail' });
    // The API's ID comes from Parameter Store at deploy time, not from a stack export.
    const parameters = template.toJSON().Parameters as Record<string, { Default?: string }>;
    const apiId = Object.entries(parameters).find(([, p]) => p.Default === '/mail/aws-serverless-mail/http-api-id')?.[0];
    expect(apiId).toBeDefined();
    expect(body).toContain(`{"Ref":"${apiId}"}`);
    expect(body).not.toContain('Fn::ImportValue');
  });

  it('alarms when the account throttles any function, as the concurrency quota is shared (#3)', () => {
    synth().hasResourceProperties('AWS::CloudWatch::Alarm', {
      AlarmName: 'aws-serverless-mail-lambda-throttled',
      Namespace: 'AWS/Lambda',
      MetricName: 'Throttles',
      Dimensions: Match.absent(),
      Threshold: 1,
      AlarmActions: Match.anyValue(),
    });
  });
});
