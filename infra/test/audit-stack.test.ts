import * as path from 'node:path';
import { App, CliCredentialsStackSynthesizer } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { describe, expect, it } from 'vitest';
import { buildApp, STACK_IDS } from '../lib/app';
import { AuditStack } from '../lib/audit-stack';
import { parseConfig } from '../lib/config';

const ENV = { account: '123456789012', region: 'ap-southeast-1' };
const BUCKET = 'aws-serverless-mail-audit-123456789012-ap-southeast-1';

function synth(): { stack: AuditStack; template: Template } {
  const stack = new AuditStack(new App(), 'TestAudit', { env: ENV });
  return { stack, template: Template.fromStack(stack) };
}

function appWith(context: Record<string, string>): string[] {
  const app = new App({ context: { 'aws:cdk:bundling-stacks': [] } });
  buildApp(app, parseConfig((key) => ({ alertEmail: 'ops@example.com', ...context })[key]), ENV.account, {
    siteDir: path.join(__dirname, 'fixtures', 'site'),
  });
  return app.node.children.map((c) => c.node.id);
}

describe('AuditStack', () => {
  it('records every management event of every region, with log file validation', () => {
    const { template } = synth();

    template.resourceCountIs('AWS::CloudTrail::Trail', 1);
    template.hasResourceProperties('AWS::CloudTrail::Trail', {
      TrailName: 'aws-serverless-mail-trail',
      IsLogging: true,
      IsMultiRegionTrail: true,
      IncludeGlobalServiceEvents: true,
      EnableLogFileValidation: true,
      EventSelectors: [{ IncludeManagementEvents: true, ReadWriteType: 'All' }],
      S3BucketName: { Ref: Match.stringLikeRegexp('^TrailBucket') },
    });
    // Only S3: CloudWatch Logs would cost per GB for little use here.
    expect(JSON.stringify(template.findResources('AWS::CloudTrail::Trail'))).not.toContain('CloudWatchLogs');
  });

  it('keeps the logs in a private, encrypted, versioned bucket that outlives the stack', () => {
    const { template } = synth();

    template.hasResource('AWS::S3::Bucket', {
      DeletionPolicy: 'Retain',
      UpdateReplacePolicy: 'Retain',
      Properties: Match.objectLike({
        BucketName: BUCKET,
        PublicAccessBlockConfiguration: {
          BlockPublicAcls: true,
          BlockPublicPolicy: true,
          IgnorePublicAcls: true,
          RestrictPublicBuckets: true,
        },
        BucketEncryption: { ServerSideEncryptionConfiguration: [{ ServerSideEncryptionByDefault: { SSEAlgorithm: 'AES256' } }] },
        VersioningConfiguration: { Status: 'Enabled' },
        OwnershipControls: { Rules: [{ ObjectOwnership: 'BucketOwnerEnforced' }] },
        LifecycleConfiguration: {
          Rules: [Match.objectLike({ Status: 'Enabled', ExpirationInDays: 365, NoncurrentVersionExpiration: { NoncurrentDays: 30 } })],
        },
      }),
    });
  });

  it('lets only CloudTrail write, for this trail, and only over TLS', () => {
    const { template } = synth();
    const [policy] = Object.values(template.findResources('AWS::S3::BucketPolicy'));
    const statements = policy?.Properties.PolicyDocument.Statement as Array<Record<string, unknown>>;

    const denies = statements.filter((s) => s.Effect === 'Deny');
    expect(denies.map((s) => s.Condition)).toContainEqual({ Bool: { 'aws:SecureTransport': 'false' } });
    const allows = statements.filter((s) => s.Effect === 'Allow');
    expect(allows.map((s) => s.Action).sort()).toEqual(['s3:GetBucketAcl', 's3:PutObject']);
    expect(allows.map((s) => s.Principal)).toEqual([
      { Service: 'cloudtrail.amazonaws.com' },
      { Service: 'cloudtrail.amazonaws.com' },
    ]);
    const onlyThisTrail = denies.find((s) => s.Sid === 'OnlyThisTrail');
    expect(onlyThisTrail?.Principal).toEqual({ Service: 'cloudtrail.amazonaws.com' });
    expect((onlyThisTrail?.Action as string[]).sort()).toEqual(['s3:GetBucketAcl', 's3:PutObject']);
    expect(JSON.stringify(onlyThisTrail?.Condition)).toMatch(/StringNotEquals.*aws:SourceArn.*:trail\/aws-serverless-mail-trail/);
  });

  it('is deployed only with direct credentials, and cannot be deleted by mistake', () => {
    const { stack } = synth();

    expect(stack.synthesizer).toBeInstanceOf(CliCredentialsStackSynthesizer);
    expect(stack.terminationProtection).toBe(true);
  });

  it('is left out of the app unless asked for, like MailAccess and the CDK guard', () => {
    expect(appWith({})).not.toContain(STACK_IDS.audit);
    expect(appWith({ audit: 'true' })).toContain(STACK_IDS.audit);
  });
});
