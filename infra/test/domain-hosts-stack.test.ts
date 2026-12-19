import { App, Stack } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as sns from 'aws-cdk-lib/aws-sns';
import { describe, expect, it } from 'vitest';
import { DomainHostsStack, hostsHandler } from '../lib/domain-hosts-stack';

const ENV = { account: '123456789012', region: 'ap-southeast-1' };
const CERT = 'arn:aws:acm:us-east-1:123456789012:certificate/0b5c5e5e-1111-4222-8333-944455556666';
const WEB_HOST = 'webmail.example.org';

function synth(): Template {
  const app = new App({ context: { 'aws:cdk:bundling-stacks': [] } });
  const support = new Stack(app, 'Support', { env: ENV });
  const table = new dynamodb.Table(support, 'Table', {
    tableName: 'aws-serverless-mail-data',
    partitionKey: { name: 'PK', type: dynamodb.AttributeType.STRING },
  });
  return Template.fromStack(
    new DomainHostsStack(app, 'TestHosts', {
      env: ENV,
      table,
      alarmTopic: new sns.Topic(support, 'Alarms'),
      web: { domain: WEB_HOST, certificateArn: CERT },
    }),
  );
}

type Statement = { Effect: string; Action: string | string[]; Resource: unknown; Condition?: Record<string, unknown> };

function statements(): Statement[] {
  return Object.values(synth().findResources('AWS::IAM::Policy')).flatMap((p) => p.Properties.PolicyDocument.Statement as Statement[]);
}

const actionsOf = (s: Statement): string[] => [s.Action].flat();
const statementWith = (action: string): Statement | undefined => statements().find((s) => actionsOf(s).includes(action));

describe('DomainHostsStack distribution', () => {
  it('is a template for tenants, over HTTPS with modern TLS, whose every answer comes from the edge function', () => {
    const template = synth();

    template.resourceCountIs('AWS::CloudFront::Distribution', 1);
    template.hasResourceProperties('AWS::CloudFront::Distribution', {
      DistributionConfig: {
        ConnectionMode: 'tenant-only',
        Enabled: true,
        ViewerCertificate: { AcmCertificateArn: CERT, SslSupportMethod: 'sni-only', MinimumProtocolVersion: 'TLSv1.2_2021' },
        DefaultCacheBehavior: {
          ViewerProtocolPolicy: 'redirect-to-https',
          AllowedMethods: ['GET', 'HEAD'],
          // Managed-CachingDisabled
          CachePolicyId: '4135ea2d-6df8-44a3-9df3-4b5a84be39ad',
          FunctionAssociations: [{ EventType: 'viewer-request', FunctionARN: Match.anyValue() }],
        },
        Origins: [Match.objectLike({ DomainName: WEB_HOST, CustomOriginConfig: Match.objectLike({ OriginProtocolPolicy: 'https-only' }) })],
      },
    });
  });

  it('gives the domains one endpoint to point to, which outlives a replacement and the stack', () => {
    synth().hasResource('AWS::CloudFront::ConnectionGroup', {
      Properties: { Name: 'aws-serverless-mail-hosts', Enabled: true, Ipv6Enabled: true },
      DeletionPolicy: 'RetainExceptOnCreate',
      UpdateReplacePolicy: 'Retain',
    });
  });
});

describe('what the names answer', () => {
  type Response = { statusCode: number; headers: Record<string, { value: string }>; body?: { encoding: string; data: string } };
  type Request = { uri: string; headers: Record<string, { value: string }> };
  const handler = new Function(`${hostsHandler(WEB_HOST, 'ap-southeast-1')}; return handler;`)() as (e: { request: Request }) => Response | Request;
  const get = (host: string | undefined, uri: string) => handler({ request: { uri, headers: host === undefined ? {} : { host: { value: host } } } });

  it('serves the MTA-STS policy: only the SES servers, over TLS', () => {
    const response = get('mta-sts.example.net', '/.well-known/mta-sts.txt') as Response;

    expect(response.statusCode).toBe(200);
    expect(response.headers['content-type']?.value).toBe('text/plain; charset=utf-8');
    expect(response.body?.data).toBe('version: STSv1\nmode: enforce\nmx: inbound-smtp.ap-southeast-1.amazonaws.com\nmax_age: 86400\n');
  });

  it.each(['/', '/.well-known/', '/.well-known/mta-sts.txt/'])('has nothing else there: %s', (uri) => {
    // A policy host must not redirect (RFC 8461 3.3).
    expect((get('MTA-STS.example.net', uri) as Response).statusCode).toBe(404);
  });

  it.each(['/', '/inbox', '/.well-known/mta-sts.txt'])('leads mail.<domain>%s to the webmail', (uri) => {
    for (const host of ['mail.example.net', undefined]) {
      const response = get(host, uri) as Response;
      expect(response.statusCode).toBe(302);
      expect(response.headers.location?.value).toBe('https://webmail.example.org/');
      expect(response.headers['strict-transport-security']?.value).toBe('max-age=2592000');
    }
  });

  it('stays out of the way of certificate validation', () => {
    for (const host of ['mail.example.net', 'mta-sts.example.net']) {
      expect(get(host, '/.well-known/pki-validation/abc.txt')).toMatchObject({ uri: '/.well-known/pki-validation/abc.txt' });
    }
  });

  it.each(['/.well-known/pki-validation/', '/.well-known/pki-validation/../../api/me', '/.well-known/pki-validation/a/b', '/x/.well-known/pki-validation/a'])(
    'lets nothing else through to the webmail: %s',
    (uri) => {
      expect(get('mail.example.net', uri)).toMatchObject({ statusCode: 302 });
      expect(get('mta-sts.example.net', uri)).toMatchObject({ statusCode: 404 });
    },
  );
});

describe('domain-hosts function', () => {
  it('runs every five minutes and knows the distribution, the group and the endpoint', () => {
    const template = synth();

    template.hasResourceProperties('AWS::Lambda::Function', {
      FunctionName: 'aws-serverless-mail-domain-hosts',
      Environment: {
        Variables: {
          TABLE_NAME: Match.anyValue(),
          HOSTS_ENDPOINT: { 'Fn::GetAtt': [Match.anyValue(), 'RoutingEndpoint'] },
          WEB_HOST,
          DISTRIBUTION_ID: Match.anyValue(),
          CONNECTION_GROUP_ID: Match.anyValue(),
          TENANT_TAG_KEY: 'managed-by',
          TENANT_TAG_VALUE: 'aws-serverless-mail',
        },
      },
    });
    template.hasResourceProperties('AWS::Events::Rule', {
      Name: 'aws-serverless-mail-domain-hosts',
      ScheduleExpression: 'rate(5 minutes)',
      State: 'ENABLED',
    });
  });

  it('writes only what it found, on the items of domains', () => {
    const writes = statements().filter((s) => s.Condition && actionsOf(s).some((a) => a.startsWith('dynamodb:')));

    expect(writes.map(actionsOf)).toEqual([['dynamodb:UpdateItem']]);
    expect(writes[0]?.Condition).toEqual({
      'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['DOM#*'] },
      // Not the status, the owner or the DKIM tokens of a domain.
      'ForAllValues:StringEquals': { 'dynamodb:Attributes': ['PK', 'SK', 'hosts'] },
      Null: { 'dynamodb:LeadingKeys': 'false', 'dynamodb:Attributes': 'false' },
    });
  });

  it("creates only tenants with the project's tag, and changes or deletes no others", () => {
    const create = statementWith('cloudfront:CreateDistributionTenant');
    const tag = statementWith('cloudfront:TagResource');
    for (const s of [create, tag]) {
      expect(s && actionsOf(s)).toHaveLength(1);
      expect(s?.Condition).toEqual({
        StringEquals: { 'aws:RequestTag/managed-by': 'aws-serverless-mail' },
        'ForAllValues:StringEquals': { 'aws:TagKeys': ['managed-by'] },
      });
    }
    // The tag opens the way to what carries it, so it goes on nothing but tenants.
    expect(JSON.stringify(tag?.Resource)).toContain(':distribution-tenant/*');

    const change = statementWith('cloudfront:UpdateDistributionTenant');
    expect(change && actionsOf(change).sort()).toEqual([
      'cloudfront:DeleteDistributionTenant',
      'cloudfront:GetDistributionTenant',
      'cloudfront:GetManagedCertificateDetails',
      'cloudfront:UpdateDistributionTenant',
    ]);
    expect(change?.Condition).toEqual({ StringEquals: { 'aws:ResourceTag/managed-by': 'aws-serverless-mail' } });
    expect(JSON.stringify(change?.Resource)).toContain(':distribution-tenant/*');
  });

  it('may touch no distribution, and nothing else without a condition but lists', () => {
    const open = statements().filter((s) => !s.Condition).flatMap(actionsOf).sort();

    expect(open).toEqual(['cloudfront:ListDistributionTenants', 'dynamodb:BatchGetItem', 'dynamodb:GetItem', 'dynamodb:Query']);
    const acm = statementWith('acm:RequestCertificate');
    expect(acm && actionsOf(acm).sort()).toEqual(['acm:DescribeCertificate', 'acm:RequestCertificate']);
    // Only CloudFront asks, on the function's behalf: it can request none itself.
    expect(acm?.Condition).toEqual({ StringEquals: { 'aws:CalledViaLast': 'cloudfront.amazonaws.com' } });
  });

  it('raises an alarm when two rounds fail within a quarter of an hour', () => {
    synth().hasResourceProperties('AWS::CloudWatch::Alarm', {
      AlarmName: 'aws-serverless-mail-domain-hosts-errors',
      AlarmDescription: Match.stringLikeRegexp('2 times in 15 minutes'),
      Period: 900,
      Threshold: 2,
    });
  });
});
