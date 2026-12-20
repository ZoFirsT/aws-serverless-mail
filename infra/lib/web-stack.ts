import { existsSync } from 'node:fs';
import * as path from 'node:path';
import { CfnOutput, Duration, RemovalPolicy, Stack, type StackProps, Token } from 'aws-cdk-lib';
import type * as apigw from 'aws-cdk-lib/aws-apigatewayv2';
import * as acm from 'aws-cdk-lib/aws-certificatemanager';
import type * as cognito from 'aws-cdk-lib/aws-cognito';
import * as cloudfront from 'aws-cdk-lib/aws-cloudfront';
import * as origins from 'aws-cdk-lib/aws-cloudfront-origins';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as s3deploy from 'aws-cdk-lib/aws-s3-deployment';
import type { Construct } from 'constructs';
import type { WebConfig } from './config';
import {
  API_HEADERS_POLICY_NAME,
  mailStoreBucketName,
  SECURITY_HEADERS_POLICY_NAME,
  SPA_FUNCTION_NAME,
  WEB_DEPLOY_FUNCTION_NAME,
  webBucketName,
} from './names';

/** The Vite build of web/, which `cdk synth` uploads. */
export const WEB_DIST_DIR = path.join(__dirname, '..', '..', 'web', 'dist');

const HSTS_MAX_AGE = Duration.days(730);
const IMMUTABLE = s3deploy.CacheControl.fromString('public, max-age=31536000, immutable');
const NO_CACHE = s3deploy.CacheControl.fromString('no-cache');
/** Vite puts content-hashed files here; nothing else may be cached for long. */
const HASHED_ASSETS = 'assets/*';
const DEPLOY_LOG_RETENTION = logs.RetentionDays.TWO_WEEKS;
/** The copy runs the AWS CLI; 128 MB (the default) is tight for a real build. */
const DEPLOY_MEMORY_MB = 512;
/** Read by web/src/config.ts; no-cache like the pages. */
const RUNTIME_CONFIG_FILE = 'config.json';

/**
 * The webmail's Content-Security-Policy.
 * - style-src allows inline styles: Fluent UI (Griffel) injects them at runtime,
 *   and a static site cannot hand out nonces.
 * - img-src allows https: so a message's remote images can load once the user
 *   asks; the message iframe narrows it with its own policy (#17).
 */
function contentSecurityPolicy(account: string, region: string): string {
  return [
    "default-src 'self'",
    "script-src 'self'",
    "style-src 'self' 'unsafe-inline'",
    "img-src 'self' data: blob: https:",
    "font-src 'self' data:",
    // The mail bucket takes uploads of files to send straight from the browser (#18).
    `connect-src 'self' https://cognito-idp.${region}.amazonaws.com https://${mailStoreBucketName(account, region)}.s3.${region}.amazonaws.com`,
    "frame-src 'self'",
    "object-src 'none'",
    "base-uri 'none'",
    "form-action 'self'",
    "frame-ancestors 'none'",
  ].join('; ');
}

/**
 * Sends app routes to index.html. Only real files pass through: anything under
 * /assets/ (so a missing asset is an error, not a page) and known files at the
 * root. Routes may contain dots, e.g. /domains/example.net.
 */
export const SPA_REWRITE = String.raw`function handler(event) {
  var request = event.request;
  var uri = request.uri;
  if (uri.indexOf('/assets/') !== 0 && !/^\/[^/]+\.(html|ico|js|png|svg|txt|webmanifest|json|xml)$/.test(uri)) {
    request.uri = '/index.html';
  }
  return request;
}`;

export interface WebStackProps extends StackProps {
  readonly httpApi: apigw.IHttpApi;
  /** The app signs in against these; they go to the browser in /config.json. */
  readonly userPool: cognito.IUserPool;
  readonly userPoolClient: cognito.IUserPoolClient;
  /** Whether MailApi has the password recovery routes, so the app offers them. */
  readonly passwordRecovery: boolean;
  /** Directory with the built site; it must contain index.html. */
  readonly siteDir: string;
  /** Unset: served on the distribution's cloudfront.net name only. */
  readonly web: WebConfig | undefined;
}

/**
 * Webmail hosting (architecture section 7): one CloudFront distribution serves
 * the React app from a private bucket and proxies /api/* to the HTTP API, so the
 * browser sees one origin and needs no CORS.
 */
export class WebStack extends Stack {
  constructor(scope: Construct, id: string, props: WebStackProps) {
    super(scope, id, props);
    if (!existsSync(path.join(props.siteDir, 'index.html'))) {
      throw new Error(`No index.html in ${props.siteDir}. Build the web app first: cd web && npm ci && npm run build`);
    }
    const bucket = this.createBucket();
    const distribution = this.createDistribution(bucket, props.httpApi, props.web);
    this.deploySite(bucket, distribution, props.siteDir, this.runtimeConfig(props));
    new CfnOutput(this, 'DistributionDomainName', { value: distribution.distributionDomainName });
    new CfnOutput(this, 'WebUrl', { value: `https://${props.web?.domain ?? distribution.distributionDomainName}` });
  }

  private createBucket(): s3.Bucket {
    return new s3.Bucket(this, 'Site', {
      bucketName: webBucketName(this.account, this.region),
      blockPublicAccess: s3.BlockPublicAccess.BLOCK_ALL,
      encryption: s3.BucketEncryption.S3_MANAGED,
      enforceSSL: true,
      // Rebuilt from git, so nothing to keep; a retained bucket with this fixed
      // name would block the next create. Deleting fails while it holds files:
      // empty it first (docs/deployment.md).
      removalPolicy: RemovalPolicy.DESTROY,
    });
  }

  private createDistribution(
    bucket: s3.IBucket,
    httpApi: apigw.IHttpApi,
    web: WebConfig | undefined,
  ): cloudfront.Distribution {
    const webHeaders = this.createSecurityHeaders(SECURITY_HEADERS_POLICY_NAME, []);
    // API Gateway's own errors (authorizer 401, throttling 429) carry no
    // Cache-Control; override false keeps the handler's own header.
    const apiHeaders = this.createSecurityHeaders(API_HEADERS_POLICY_NAME, [
      { header: 'Cache-Control', value: 'no-store', override: false },
    ]);
    const apiDomain = `${httpApi.apiId}.execute-api.${this.region}.${this.urlSuffix}`;
    return new cloudfront.Distribution(this, 'Distribution', {
      comment: 'aws-serverless-mail webmail',
      defaultRootObject: 'index.html',
      priceClass: cloudfront.PriceClass.PRICE_CLASS_200,
      httpVersion: cloudfront.HttpVersion.HTTP2_AND_3,
      ...(web && {
        domainNames: [web.domain],
        certificate: acm.Certificate.fromCertificateArn(this, 'Certificate', web.certificateArn),
        minimumProtocolVersion: cloudfront.SecurityPolicyProtocol.TLS_V1_2_2025,
      }),
      defaultBehavior: {
        // LIST lets S3 answer 404 for a missing file; without it S3 says 403,
        // which hides a missing asset as a permissions error (#114, T3).
        origin: origins.S3BucketOrigin.withOriginAccessControl(bucket, {
          originAccessLevels: [cloudfront.AccessLevel.READ, cloudfront.AccessLevel.LIST],
        }),
        viewerProtocolPolicy: cloudfront.ViewerProtocolPolicy.REDIRECT_TO_HTTPS,
        allowedMethods: cloudfront.AllowedMethods.ALLOW_GET_HEAD,
        cachePolicy: cloudfront.CachePolicy.CACHING_OPTIMIZED,
        responseHeadersPolicy: webHeaders,
        functionAssociations: [
          {
            eventType: cloudfront.FunctionEventType.VIEWER_REQUEST,
            function: new cloudfront.Function(this, 'SpaRewrite', {
              functionName: SPA_FUNCTION_NAME,
              runtime: cloudfront.FunctionRuntime.JS_2_0,
              code: cloudfront.FunctionCode.fromInline(SPA_REWRITE),
            }),
          },
        ],
      },
      additionalBehaviors: {
        // API Gateway rejects a forwarded Host header, and responses depend on Authorization.
        '/api/*': {
          origin: new origins.HttpOrigin(apiDomain, { protocolPolicy: cloudfront.OriginProtocolPolicy.HTTPS_ONLY }),
          viewerProtocolPolicy: cloudfront.ViewerProtocolPolicy.HTTPS_ONLY,
          // Every method: the API needs a bearer token and sets no cookies, so no CSRF.
          allowedMethods: cloudfront.AllowedMethods.ALLOW_ALL,
          cachePolicy: cloudfront.CachePolicy.CACHING_DISABLED,
          originRequestPolicy: cloudfront.OriginRequestPolicy.ALL_VIEWER_EXCEPT_HOST_HEADER,
          responseHeadersPolicy: apiHeaders,
        },
      },
    });
  }

  private createSecurityHeaders(
    name: string,
    extraHeaders: cloudfront.ResponseCustomHeader[],
  ): cloudfront.ResponseHeadersPolicy {
    return new cloudfront.ResponseHeadersPolicy(this, name, {
      responseHeadersPolicyName: name,
      securityHeadersBehavior: {
        strictTransportSecurity: { accessControlMaxAge: HSTS_MAX_AGE, includeSubdomains: true, override: true },
        frameOptions: { frameOption: cloudfront.HeadersFrameOption.DENY, override: true },
        contentTypeOptions: { override: true },
        // Opening a link from a message must not tell the site where it came from.
        referrerPolicy: { referrerPolicy: cloudfront.HeadersReferrerPolicy.NO_REFERRER, override: true },
        contentSecurityPolicy: { contentSecurityPolicy: contentSecurityPolicy(this.account, this.region), override: true },
      },
      customHeadersBehavior: {
        customHeaders: [
          { header: 'Permissions-Policy', value: 'camera=(), microphone=(), geolocation=(), payment=()', override: true },
          { header: 'Cross-Origin-Opener-Policy', value: 'same-origin', override: true },
          ...extraHeaders,
        ],
      },
    });
  }

  /**
   * Hashed assets first, then the pages that point at them, so a visitor never
   * gets an index.html whose assets are missing. Old assets stay (no prune) for
   * tabs still running the previous build.
   */
  /**
   * Public settings the app reads at startup, resolved at deploy time, so the
   * same build works in any account. None of them is a secret.
   */
  private runtimeConfig(props: WebStackProps): s3deploy.ISource {
    return s3deploy.Source.jsonData(RUNTIME_CONFIG_FILE, {
      region: this.region,
      userPoolId: props.userPool.userPoolId,
      userPoolClientId: props.userPoolClient.userPoolClientId,
      passwordRecovery: props.passwordRecovery,
    });
  }

  private deploySite(
    bucket: s3.IBucket,
    distribution: cloudfront.IDistribution,
    siteDir: string,
    config: s3deploy.ISource,
  ): void {
    const logGroup = new logs.LogGroup(this, 'DeployLogs', {
      logGroupName: `/aws/lambda/${WEB_DEPLOY_FUNCTION_NAME}`,
      retention: DEPLOY_LOG_RETENTION,
      removalPolicy: RemovalPolicy.DESTROY,
    });
    const common = {
      sources: [s3deploy.Source.asset(siteDir)],
      destinationBucket: bucket,
      prune: false,
      logGroup,
      memoryLimit: DEPLOY_MEMORY_MB,
    };
    const assets = new s3deploy.BucketDeployment(this, 'DeployAssets', {
      ...common,
      exclude: ['*'],
      include: [HASHED_ASSETS],
      cacheControl: [IMMUTABLE],
    });
    const pages = new s3deploy.BucketDeployment(this, 'DeployPages', {
      ...common,
      sources: [...common.sources, config],
      exclude: [HASHED_ASSETS],
      cacheControl: [NO_CACHE],
      distribution,
      distributionPaths: ['/*'],
    });
    pages.node.addDependency(assets);
    this.nameDeployFunction();
  }

  /**
   * BucketDeployment has no name option; the operator role needs the prefix
   * (ADR-014). A fixed name means a change that replaces the function (e.g. a
   * new runtime after a CDK upgrade) needs a new name: bump the suffix.
   */
  private nameDeployFunction(): void {
    const unnamed = this.node
      .findAll()
      .filter((c): c is lambda.CfnFunction => c instanceof lambda.CfnFunction)
      // An L2 function without a name gets a lazy token, not undefined.
      .filter((f) => f.functionName === undefined || Token.isUnresolved(f.functionName));
    const [deployFunction] = unnamed;
    if (unnamed.length !== 1 || !deployFunction) {
      throw new Error(`Expected one unnamed BucketDeployment function, found ${unnamed.length}`);
    }
    deployFunction.functionName = WEB_DEPLOY_FUNCTION_NAME;
  }
}
