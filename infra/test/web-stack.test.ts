import * as path from 'node:path';
import { App, Stack } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import * as apigw from 'aws-cdk-lib/aws-apigatewayv2';
import { describe, expect, it } from 'vitest';
import { WebStack } from '../lib/web-stack';

const ENV = { account: '123456789012', region: 'ap-southeast-1' };
const SITE = path.join(__dirname, 'fixtures', 'site');
const CERT = 'arn:aws:acm:us-east-1:123456789012:certificate/0b5c5e5e-1111-4222-8333-944455556666';

function synth(web?: { domain: string; certificateArn: string }): Template {
  const app = new App();
  const support = new Stack(app, 'Support', { env: ENV });
  const httpApi = new apigw.HttpApi(support, 'Api', { createDefaultStage: false });
  return Template.fromStack(new WebStack(app, 'TestWeb', { env: ENV, httpApi, siteDir: SITE, web }));
}

type Behavior = Record<string, unknown>;

function distributionConfig(template: Template): Record<string, unknown> {
  const distribution = Object.values(template.findResources('AWS::CloudFront::Distribution'))[0];
  return distribution?.Properties.DistributionConfig as Record<string, unknown>;
}

function headersConfig(template: Template): Record<string, unknown> {
  const policy = Object.values(template.findResources('AWS::CloudFront::ResponseHeadersPolicy'))[0];
  return policy?.Properties.ResponseHeadersPolicyConfig as Record<string, unknown>;
}

describe('WebStack site bucket', () => {
  it('is private, encrypted, TLS-only and kept when the stack goes', () => {
    const template = synth();

    template.hasResource('AWS::S3::Bucket', {
      Properties: {
        BucketName: 'aws-serverless-mail-web-123456789012-ap-southeast-1',
        PublicAccessBlockConfiguration: {
          BlockPublicAcls: true,
          BlockPublicPolicy: true,
          IgnorePublicAcls: true,
          RestrictPublicBuckets: true,
        },
        BucketEncryption: Match.objectLike({}),
      },
      DeletionPolicy: 'Retain',
    });
  });

  it('may be read only by this distribution, through origin access control', () => {
    const template = synth();

    template.resourceCountIs('AWS::CloudFront::OriginAccessControl', 1);
    const policy = JSON.stringify(template.findResources('AWS::S3::BucketPolicy'));
    expect(policy).toContain('cloudfront.amazonaws.com');
    expect(policy).toContain('AWS:SourceArn');
    expect(policy).toContain('aws:SecureTransport');
  });
});

describe('WebStack distribution', () => {
  it('serves the app from S3 over HTTPS, with index.html as the root', () => {
    const config = distributionConfig(synth());

    const behavior = config.DefaultCacheBehavior as Behavior;
    expect(config.DefaultRootObject).toBe('index.html');
    expect(behavior.ViewerProtocolPolicy).toBe('redirect-to-https');
    expect(behavior.AllowedMethods).toEqual(['GET', 'HEAD', 'OPTIONS']);
  });

  it('rewrites app routes to index.html at the edge, not with error pages that would hide API errors', () => {
    const template = synth();

    const config = distributionConfig(template);
    expect(config.CustomErrorResponses).toBeUndefined();
    const behavior = config.DefaultCacheBehavior as Behavior;
    expect(behavior.FunctionAssociations).toEqual([{ EventType: 'viewer-request', FunctionARN: expect.anything() }]);
    template.hasResourceProperties('AWS::CloudFront::Function', {
      Name: 'aws-serverless-mail-web-spa',
      FunctionConfig: Match.objectLike({ Runtime: 'cloudfront-js-2.0' }),
    });
  });

  it('sends /api/* to the HTTP API without caching, with the Authorization header but not the Host header', () => {
    const config = distributionConfig(synth());

    const api = (config.CacheBehaviors as Behavior[]).find((b) => b.PathPattern === '/api/*');
    expect(api?.ViewerProtocolPolicy).toBe('https-only');
    expect(api?.AllowedMethods).toEqual(['GET', 'HEAD', 'OPTIONS', 'PUT', 'PATCH', 'POST', 'DELETE']);
    // Managed-CachingDisabled and Managed-AllViewerExceptHostHeader
    expect(api?.CachePolicyId).toBe('4135ea2d-6df8-44a3-9df3-4b5a84be39ad');
    expect(api?.OriginRequestPolicyId).toBe('b689b0a8-53d0-40ab-baf2-68738e2966ac');
    const origins = JSON.stringify(config.Origins);
    expect(origins).toContain('execute-api');
    expect(origins).toContain('"OriginProtocolPolicy":"https-only"');
  });

  it('uses no custom domain until one is configured', () => {
    const config = distributionConfig(synth());

    expect(config.Aliases).toBeUndefined();
    expect(config.ViewerCertificate).toBeUndefined();
  });

  it('serves the configured domain with its certificate and modern TLS only', () => {
    const config = distributionConfig(synth({ domain: 'portal.example.net', certificateArn: CERT }));

    expect(config.Aliases).toEqual(['portal.example.net']);
    expect(config.ViewerCertificate).toEqual({
      AcmCertificateArn: CERT,
      MinimumProtocolVersion: 'TLSv1.2_2021',
      SslSupportMethod: 'sni-only',
    });
  });

  it('exports its domain name for the DNS record and the site URL', () => {
    const template = synth();

    template.hasOutput('DistributionDomainName', {});
    template.hasOutput('WebUrl', {});
  });
});

describe('WebStack security headers', () => {
  it('apply to the app and the API', () => {
    const template = synth();

    const config = distributionConfig(template);
    const behaviors = [config.DefaultCacheBehavior as Behavior, ...(config.CacheBehaviors as Behavior[])];
    for (const behavior of behaviors) {
      expect(behavior.ResponseHeadersPolicyId).toEqual(expect.anything());
    }
    expect(headersConfig(template).Name).toBe('aws-serverless-mail-web-security');
  });

  it('pin HTTPS, forbid framing and sniffing, and send no referrer', () => {
    const security = headersConfig(synth()).SecurityHeadersConfig as Record<string, Record<string, unknown>>;

    expect(security.StrictTransportSecurity).toMatchObject({ AccessControlMaxAgeSec: 63072000, IncludeSubdomains: true, Override: true });
    expect(security.FrameOptions).toMatchObject({ FrameOption: 'DENY', Override: true });
    expect(security.ContentTypeOptions).toMatchObject({ Override: true });
    expect(security.ReferrerPolicy).toMatchObject({ ReferrerPolicy: 'no-referrer', Override: true });
  });

  it('allow scripts only from the site, and styles inline for Fluent UI', () => {
    const security = headersConfig(synth()).SecurityHeadersConfig as Record<string, Record<string, string>>;

    const csp = Object.fromEntries(
      (security.ContentSecurityPolicy?.ContentSecurityPolicy ?? '')
        .split(';')
        .map((d) => d.trim().split(/\s+/))
        .map(([name, ...values]) => [name, values]),
    );
    expect(csp['default-src']).toEqual(["'self'"]);
    expect(csp['script-src']).toEqual(["'self'"]);
    expect(csp['style-src']).toEqual(["'self'", "'unsafe-inline'"]);
    expect(csp['connect-src']).toEqual(["'self'", 'https://cognito-idp.ap-southeast-1.amazonaws.com']);
    expect(csp['object-src']).toEqual(["'none'"]);
    expect(csp['frame-ancestors']).toEqual(["'none'"]);
    expect(csp['base-uri']).toEqual(["'none'"]);
  });
});

describe('WebStack site deployment', () => {
  it('uploads hashed assets as immutable and everything else as no-cache, then invalidates', () => {
    const template = synth();

    const deployments = Object.values(template.findResources('Custom::CDKBucketDeployment'));
    const byCache = Object.fromEntries(
      deployments.map((d) => [JSON.stringify(d.Properties.SystemMetadata), d.Properties]),
    );
    expect(Object.keys(byCache).sort()).toEqual([
      JSON.stringify({ 'cache-control': 'no-cache' }),
      JSON.stringify({ 'cache-control': 'public, max-age=31536000, immutable' }),
    ].sort());
    const pages = byCache[JSON.stringify({ 'cache-control': 'no-cache' })];
    expect(pages?.DistributionPaths).toEqual(['/*']);
    for (const deployment of deployments) {
      expect(deployment.Properties.Prune).toBe(false);
    }
  });

  it('runs its copy function under the project prefix', () => {
    const template = synth();

    template.hasResourceProperties('AWS::Lambda::Function', { FunctionName: 'aws-serverless-mail-web-deploy' });
    const names = Object.values(template.findResources('AWS::Lambda::Function')).map((f) => f.Properties.FunctionName);
    expect(names.every((n) => typeof n === 'string' && n.startsWith('aws-serverless-mail-'))).toBe(true);
  });
});
