import * as path from 'node:path';
import { App, Stack } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import * as apigw from 'aws-cdk-lib/aws-apigatewayv2';
import * as cognito from 'aws-cdk-lib/aws-cognito';
import { describe, expect, it } from 'vitest';
import { SPA_REWRITE, WebStack } from '../lib/web-stack';

const ENV = { account: '123456789012', region: 'ap-southeast-1' };
const SITE = path.join(__dirname, 'fixtures', 'site');
const CERT = 'arn:aws:acm:us-east-1:123456789012:certificate/0b5c5e5e-1111-4222-8333-944455556666';

function synth(web?: { domain: string; certificateArn: string }): Template {
  const app = new App();
  const support = new Stack(app, 'Support', { env: ENV });
  const httpApi = new apigw.HttpApi(support, 'Api', { createDefaultStage: false });
  const userPool = new cognito.UserPool(support, 'Pool');
  const userPoolClient = userPool.addClient('WebClient');
  return Template.fromStack(
    new WebStack(app, 'TestWeb', { env: ENV, httpApi, userPool, userPoolClient, passwordRecovery: true, siteDir: SITE, web }),
  );
}

type Behavior = Record<string, unknown>;

function distributionConfig(template: Template): Record<string, unknown> {
  const distribution = Object.values(template.findResources('AWS::CloudFront::Distribution'))[0];
  return distribution?.Properties.DistributionConfig as Record<string, unknown>;
}

function headersConfig(template: Template): Record<string, unknown> {
  const policy = Object.values(template.findResources('AWS::CloudFront::ResponseHeadersPolicy')).find(
    (p) => p.Properties.ResponseHeadersPolicyConfig.Name === 'aws-serverless-mail-web-security',
  );
  return policy?.Properties.ResponseHeadersPolicyConfig as Record<string, unknown>;
}

describe('WebStack site bucket', () => {
  it('is private, encrypted and TLS-only, and goes with the stack (a retained bucket would block a redeploy)', () => {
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
      DeletionPolicy: 'Delete',
    });
  });

  it('may be read and listed only by this distribution, through origin access control', () => {
    const template = synth();

    template.resourceCountIs('AWS::CloudFront::OriginAccessControl', 1);
    const policy = Object.values(template.findResources('AWS::S3::BucketPolicy'))[0];
    const statements = policy?.Properties.PolicyDocument.Statement as Record<string, unknown>[];
    const cloudfront = statements.filter((s) => (s.Principal as { Service?: unknown } | undefined)?.Service === 'cloudfront.amazonaws.com');
    // ListBucket makes S3 answer 404, not 403, for a file that is not there (#114, T3).
    expect(cloudfront.flatMap((s) => s.Action).sort()).toEqual(['s3:GetObject', 's3:ListBucket']);
    for (const s of cloudfront) {
      expect(s.Effect).toBe('Allow');
      expect(JSON.stringify(s.Condition)).toContain('AWS:SourceArn');
    }
    expect(JSON.stringify(statements)).toContain('aws:SecureTransport');
  });
});

describe('WebStack distribution', () => {
  it('serves the app from S3 over HTTPS, with index.html as the root', () => {
    const config = distributionConfig(synth());

    const behavior = config.DefaultCacheBehavior as Behavior;
    expect(config.DefaultRootObject).toBe('index.html');
    expect(behavior.ViewerProtocolPolicy).toBe('redirect-to-https');
    expect(behavior.AllowedMethods).toEqual(['GET', 'HEAD']);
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
    // Every method reaches the API, which needs a bearer token (no cookies, so no CSRF).
    expect(api?.AllowedMethods).toEqual(['GET', 'HEAD', 'OPTIONS', 'PUT', 'PATCH', 'POST', 'DELETE']);
    expect(JSON.stringify(config.Origins)).not.toContain('OriginPath');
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
      MinimumProtocolVersion: 'TLSv1.2_2025',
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
  it('apply to the app and the API, and the API never lets browsers or proxies store a response', () => {
    const template = synth();

    const config = distributionConfig(template);
    const behaviors = [config.DefaultCacheBehavior as Behavior, ...(config.CacheBehaviors as Behavior[])];
    expect(new Set(behaviors.map((b) => JSON.stringify(b.ResponseHeadersPolicyId))).size).toBe(2);
    const policies = Object.values(template.findResources('AWS::CloudFront::ResponseHeadersPolicy')).map(
      (p) => p.Properties.ResponseHeadersPolicyConfig as { Name: string } & Record<string, unknown>,
    );
    expect(policies.map((p) => p.Name).sort()).toEqual(['aws-serverless-mail-api-security', 'aws-serverless-mail-web-security']);
    const api = policies.find((p) => p.Name === 'aws-serverless-mail-api-security');
    // override false: an API error from API Gateway gets no-store, the Go handler's own header still wins.
    expect(api?.CustomHeadersConfig).toEqual({ Items: expect.arrayContaining([{ Header: 'Cache-Control', Value: 'no-store', Override: false }]) });
    expect(api?.SecurityHeadersConfig).toEqual(headersConfig(template).SecurityHeadersConfig);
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
    // The mail bucket takes uploads of files to send straight from the browser (#18).
    expect(csp['connect-src']).toEqual([
      "'self'",
      'https://cognito-idp.ap-southeast-1.amazonaws.com',
      'https://aws-serverless-mail-store-123456789012-ap-southeast-1.s3.ap-southeast-1.amazonaws.com',
    ]);
    expect(csp['object-src']).toEqual(["'none'"]);
    expect(csp['frame-ancestors']).toEqual(["'none'"]);
    expect(csp['base-uri']).toEqual(["'none'"]);
    expect(csp['frame-src']).toEqual(["'self'"]);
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

  it('runs its one copy function under the project prefix, with room for a real site', () => {
    const template = synth();

    template.resourceCountIs('AWS::Lambda::Function', 1);
    template.hasResourceProperties('AWS::Lambda::Function', { MemorySize: 512 });
    template.hasResourceProperties('AWS::Lambda::Function', { FunctionName: 'aws-serverless-mail-web-deploy' });
    const names = Object.values(template.findResources('AWS::Lambda::Function')).map((f) => f.Properties.FunctionName);
    expect(names.every((n) => typeof n === 'string' && n.startsWith('aws-serverless-mail-'))).toBe(true);
  });
});

describe('WebStack runtime config', () => {
  it('publishes the region, pool and client as /config.json with the pages, so one build fits any deployment', () => {
    const template = synth();

    const pages = Object.values(template.findResources('Custom::CDKBucketDeployment')).find(
      (d) => JSON.stringify(d.Properties.SystemMetadata) === JSON.stringify({ 'cache-control': 'no-cache' }),
    );
    const sources = pages?.Properties.SourceObjectKeys as unknown[];
    expect(sources).toHaveLength(2);
    const markers = JSON.stringify(pages?.Properties.SourceMarkers);
    expect(markers).toMatch(/Support:ExportsOutputRefPool/);
    expect(markers).toMatch(/Support:ExportsOutputRefPoolWebClient/);
  });
});

describe('SPA rewrite function', () => {
  const handler = new Function(`${SPA_REWRITE}; return handler;`)() as (e: { request: { uri: string } }) => {
    uri: string;
  };
  const rewrite = (uri: string): string => handler({ request: { uri } }).uri;

  it.each(['/', '/inbox', '/inbox/42', '/domains/example.net', '/users/first.last', '/settings/'])(
    'serves the app for the route %s',
    (uri) => {
      expect(rewrite(uri)).toBe('/index.html');
    },
  );

  it.each(['/index.html', '/favicon.svg', '/robots.txt', '/sw.js', '/manifest.webmanifest', '/assets/index-abc.js', '/assets/missing.css'])(
    'serves the file %s as is, so a missing asset is an error and not a page',
    (uri) => {
      expect(rewrite(uri)).toBe(uri);
    },
  );
});
