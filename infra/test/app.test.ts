import * as path from 'node:path';
import { App, Stack } from 'aws-cdk-lib';
import { Template } from 'aws-cdk-lib/assertions';
import { describe, expect, it } from 'vitest';
import { buildApp, STACK_IDS } from '../lib/app';
import { parseConfig } from '../lib/config';

function build(extraContext: Record<string, string> = {}): App {
  // Skip Go bundling in unit tests; `cdk synth` bundles for real.
  const app = new App({ context: { 'aws:cdk:bundling-stacks': [] } });
  const config = parseConfig((key) => ({ alertEmail: 'ops@example.com', ...extraContext })[key]);
  buildApp(app, config, '123456789012', { siteDir: path.join(__dirname, 'fixtures', 'site') });
  return app;
}

const WEB = {
  webDomain: 'webmail.example.net',
  webCertificateArn: 'arn:aws:acm:us-east-1:123456789012:certificate/0b5c5e5e-1111-4222-8333-944455556666',
};

describe('buildApp', () => {
  it('creates the core stacks in ap-southeast-1', () => {
    const app = build();

    const stacks = app.node.children.filter((c): c is Stack => c instanceof Stack);

    expect(stacks.map((s) => s.node.id).sort()).toEqual(
      [
        STACK_IDS.foundation,
        STACK_IDS.githubOidc,
        STACK_IDS.data,
        STACK_IDS.notifications,
        STACK_IDS.inbound,
        STACK_IDS.outbound,
        STACK_IDS.auth,
        STACK_IDS.api,
        STACK_IDS.web,
        STACK_IDS.observability,
      ].sort(),
    );
    for (const stack of stacks) {
      expect(stack.region).toBe('ap-southeast-1');
      expect(stack.account).toBe('123456789012');
    }
  });

  it('adds the access stack once Identity Center is configured', () => {
    const app = build({
      identityCenterInstanceArn: 'arn:aws:sso:::instance/ssoins-1234567890abcdef',
      identityStoreId: 'd-1234567890',
    });

    const ids = app.node.children.filter((c): c is Stack => c instanceof Stack).map((s) => s.node.id);

    expect(ids).toContain(STACK_IDS.access);
  });

  it("gives domains their own names once the webmail has one, and tells the functions that show a domain", () => {
    const stackOf = (app: App, id: string) => app.node.tryFindChild(id) as Stack | undefined;
    const hostsSettings = (app: App) =>
      Object.values(Template.fromStack(stackOf(app, STACK_IDS.api) as Stack).findResources('AWS::Lambda::Function'))
        .filter((f) => f.Properties.Environment?.Variables.HOSTS_ENDPOINT)
        .map((f) => [f.Properties.FunctionName, f.Properties.Environment.Variables.WEB_HOST]);

    expect(stackOf(build(), STACK_IDS.hosts)).toBeUndefined();
    expect(hostsSettings(build())).toEqual([]);
    const app = build(WEB);
    expect(stackOf(app, STACK_IDS.hosts)).toBeDefined();
    expect(hostsSettings(app).sort()).toEqual([
      ['aws-serverless-mail-admin-domains', 'webmail.example.net'],
      ['aws-serverless-mail-api', 'webmail.example.net'],
    ]);
  });

  it('alarms when any of the mail functions crashes or times out', () => {
    // Password recovery exists only with a platform sender.
    const app = build({ authMailFrom: 'noreply@example.net' });

    const alarmNames = app.node.children
      .filter((c): c is Stack => c instanceof Stack)
      .flatMap((stack) => Object.values(Template.fromStack(stack).findResources('AWS::CloudWatch::Alarm')))
      .map((alarm) => alarm.Properties.AlarmName as string);

    for (const fn of ['api', 'admin-users', 'admin-domains', 'mailbox', 'submit', 'ingest', 'sender', 'events', 'recovery', 'notifier']) {
      expect(alarmNames).toContain(`aws-serverless-mail-${fn}-errors`);
    }
  });

  it('tags taggable resources with the project name', () => {
    const app = build();

    const oidc = Template.fromStack(app.node.findChild(STACK_IDS.githubOidc) as Stack);

    oidc.hasResourceProperties('AWS::IAM::Role', {
      Tags: [{ Key: 'Project', Value: 'aws-serverless-mail' }],
    });
  });

  it('tags the user pool, which the operator may manage only by that tag (MailAccess)', () => {
    const app = build();

    const auth = Template.fromStack(app.node.findChild(STACK_IDS.auth) as Stack);

    auth.hasResourceProperties('AWS::Cognito::UserPool', {
      UserPoolTags: { Project: 'aws-serverless-mail' },
    });
  });
});

/** Name property of each resource type the operator permission set may change (ADR-014). */
const NAMED_RESOURCE_TYPES: Readonly<Record<string, string>> = {
  'AWS::Lambda::Function': 'FunctionName',
  'AWS::SQS::Queue': 'QueueName',
  'AWS::DynamoDB::Table': 'TableName',
  'AWS::S3::Bucket': 'BucketName',
  'AWS::StepFunctions::StateMachine': 'StateMachineName',
  'AWS::Cognito::UserPool': 'UserPoolName',
  'AWS::ApiGatewayV2::Api': 'Name',
  'AWS::Events::Rule': 'Name',
  'AWS::CloudWatch::Alarm': 'AlarmName',
  'AWS::CloudFront::Function': 'Name',
  'AWS::CloudFront::ResponseHeadersPolicy': 'ResponseHeadersPolicyConfig.Name',
  'AWS::CloudFront::ConnectionGroup': 'Name',
};

type CfnResource = { Type: string; Properties?: Record<string, unknown> };

describe('resource naming (ADR-014, #36)', () => {
  it('names every operable resource with the project prefix', () => {
    const app = build({ ...WEB, authMailFrom: 'noreply@example.net' });
    const stacks = app.node.children.filter((c): c is Stack => c instanceof Stack);

    const named: string[] = [];
    const offenders: string[] = [];
    for (const stack of stacks) {
      const resources = (Template.fromStack(stack).toJSON().Resources ?? {}) as Record<string, CfnResource>;
      for (const [logicalId, resource] of Object.entries(resources)) {
        const nameProperty = NAMED_RESOURCE_TYPES[resource.Type];
        if (!nameProperty) {
          continue;
        }
        const name = nameProperty.split('.').reduce<unknown>(
          (value, key) => (value as Record<string, unknown> | undefined)?.[key],
          resource.Properties,
        );
        const target = typeof name === 'string' && name.startsWith('aws-serverless-mail-') ? named : offenders;
        target.push(`${stack.node.id}/${logicalId}`);
      }
    }

    expect(offenders).toEqual([]);
    expect(named.length).toBeGreaterThan(0);
  });
});
