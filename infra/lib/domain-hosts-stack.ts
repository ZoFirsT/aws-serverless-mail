import { ArnFormat, CfnOutput, Duration, RemovalPolicy, Stack, type StackProps } from 'aws-cdk-lib';
import * as cloudfront from 'aws-cdk-lib/aws-cloudfront';
import type * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as events from 'aws-cdk-lib/aws-events';
import * as targets from 'aws-cdk-lib/aws-events-targets';
import * as iam from 'aws-cdk-lib/aws-iam';
import type * as lambda from 'aws-cdk-lib/aws-lambda';
import type * as sns from 'aws-cdk-lib/aws-sns';
import type { Construct } from 'constructs';
import { alarmOnErrors, EVERY_5_MINUTES_ALARM } from './alarms';
import type { WebConfig } from './config';
import { goFunction } from './go-code';
import {
  CONNECTION_GROUP_NAME,
  DOMAIN_HOSTS_FUNCTION_NAME,
  DOMAIN_HOSTS_RULE_NAME,
  HOSTS_EDGE_FUNCTION_NAME,
  HOSTS_TENANT_TAG,
} from './names';
import { grantScopedWrites, grantTableReads, type ScopedWrite } from './table-grants';

/** How often DNS is looked at: a domain's names work within minutes of being published. */
const CHECK_EVERY = Duration.minutes(5);
/** The function starts nothing new 20 s before this, and ends before the next round begins. */
const CHECK_TIMEOUT = Duration.minutes(4);
const CHECK_MEMORY_MB = 256;
/** What it found, and nothing else of a domain. */
const HOSTS_WRITES: readonly ScopedWrite[] = [
  { keys: ['DOM#*'], actions: ['dynamodb:UpdateItem'], attributes: ['PK', 'SK', 'hosts'] },
];

const ORIGIN_ID = 'webmail';
/**
 * How long other servers keep the MTA-STS policy: a day, the shortest that is
 * of use, so a domain that leaves the platform waits a day and not weeks
 * before it moves its MX record (docs/dns-setup.md).
 */
const MTA_STS_MAX_AGE = Duration.days(1);
/** Browsers then go to mail.<domain> over HTTPS only; not for its subdomains, which are the domain's own. */
const HSTS_MAX_AGE = Duration.days(30);

/**
 * What every domain's names answer, at the edge: mta-sts.<domain> has the
 * policy that its mail goes to SES over TLS (RFC 8461), and mail.<domain>
 * leads to the webmail. Only certificate validation goes further.
 */
export function hostsHandler(webHost: string, region: string): string {
  const policy = [
    'version: STSv1',
    'mode: enforce',
    `mx: inbound-smtp.${region}.amazonaws.com`,
    `max_age: ${MTA_STS_MAX_AGE.toSeconds()}`,
    '',
  ].join('\n');
  return `function handler(event) {
  var request = event.request;
  if (/^[/][.]well-known[/]pki-validation[/][A-Za-z0-9._-]+$/.test(request.uri)) {
    return request;
  }
  var host = request.headers.host ? request.headers.host.value.toLowerCase() : '';
  if (host.indexOf('mta-sts.') !== 0) {
    return {
      statusCode: 302,
      statusDescription: 'Found',
      headers: {
        location: { value: ${JSON.stringify(`https://${webHost}/`)} },
        'strict-transport-security': { value: 'max-age=${HSTS_MAX_AGE.toSeconds()}' },
      },
    };
  }
  if (request.uri !== '/.well-known/mta-sts.txt') {
    return { statusCode: 404, statusDescription: 'Not Found', headers: {} };
  }
  return {
    statusCode: 200,
    statusDescription: 'OK',
    headers: { 'content-type': { value: 'text/plain; charset=utf-8' } },
    body: { encoding: 'text', data: ${JSON.stringify(policy)} },
  };
}`;
}

export interface DomainHostsStackProps extends StackProps {
  readonly table: dynamodb.ITable;
  readonly alarmTopic: sns.ITopic;
  readonly web: WebConfig;
}

/**
 * The hosted domains' own names on the web (#114, ADR-018): a CloudFront
 * distribution that only says what they answer, a connection group whose
 * endpoint they point to, and the function that gives each domain a
 * distribution tenant with its names and their certificate
 * (backend/internal/domainhosts).
 */
export class DomainHostsStack extends Stack {
  /** The CloudFront name that the domains' names point to. */
  readonly endpoint: string;

  constructor(scope: Construct, id: string, props: DomainHostsStackProps) {
    super(scope, id, props);
    const distribution = this.createDistribution(props.web);
    const group = new cloudfront.CfnConnectionGroup(this, 'ConnectionGroup', {
      name: CONNECTION_GROUP_NAME,
      enabled: true,
      ipv6Enabled: true,
    });
    // Domains that other people run point to its endpoint: a new one would cut them all off.
    group.applyRemovalPolicy(RemovalPolicy.RETAIN_ON_UPDATE_OR_DELETE);
    this.endpoint = group.attrRoutingEndpoint;
    this.createFunction(props, distribution.attrId, group.attrId);
    new CfnOutput(this, 'HostsEndpoint', { value: this.endpoint });
  }

  private createDistribution(web: WebConfig): cloudfront.CfnDistribution {
    const edge = new cloudfront.Function(this, 'EdgeFunction', {
      functionName: HOSTS_EDGE_FUNCTION_NAME,
      comment: "Answers for the hosted domains' own names",
      runtime: cloudfront.FunctionRuntime.JS_2_0,
      code: cloudfront.FunctionCode.fromInline(hostsHandler(web.domain, this.region)),
    });
    // CDK's Distribution has no multi-tenant mode yet.
    return new cloudfront.CfnDistribution(this, 'Distribution', {
      distributionConfig: {
        comment: "aws-serverless-mail: the hosted domains' own names",
        connectionMode: 'tenant-only',
        enabled: true,
        httpVersion: cloudfront.HttpVersion.HTTP2_AND_3,
        // Each tenant has its own certificate, unless this one covers its names,
        // as a wildcard does for the platform's own domain. It is here for the
        // TLS versions, which CloudFront only lets a distribution with one choose.
        viewerCertificate: {
          acmCertificateArn: web.certificateArn,
          sslSupportMethod: cloudfront.SSLMethod.SNI,
          minimumProtocolVersion: cloudfront.SecurityPolicyProtocol.TLS_V1_2_2021,
        },
        origins: [
          {
            id: ORIGIN_ID,
            domainName: web.domain,
            customOriginConfig: { originProtocolPolicy: cloudfront.OriginProtocolPolicy.HTTPS_ONLY, originSslProtocols: ['TLSv1.2'] },
          },
        ],
        defaultCacheBehavior: {
          targetOriginId: ORIGIN_ID,
          viewerProtocolPolicy: cloudfront.ViewerProtocolPolicy.REDIRECT_TO_HTTPS,
          allowedMethods: cloudfront.AllowedMethods.ALLOW_GET_HEAD.methods,
          cachePolicyId: cloudfront.CachePolicy.CACHING_DISABLED.cachePolicyId,
          functionAssociations: [{ eventType: cloudfront.FunctionEventType.VIEWER_REQUEST, functionArn: edge.functionArn }],
        },
      },
    });
  }

  private createFunction({ table, alarmTopic, web }: DomainHostsStackProps, distributionId: string, connectionGroupId: string): void {
    const fn = goFunction(this, 'DomainHostsFunction', DOMAIN_HOSTS_FUNCTION_NAME, 'domain-hosts', {
      description: "Keeps the CloudFront tenants in line with the hosted domains' DNS, every 5 minutes",
      memorySize: CHECK_MEMORY_MB,
      timeout: CHECK_TIMEOUT,
      environment: {
        TABLE_NAME: table.tableName,
        HOSTS_ENDPOINT: this.endpoint,
        WEB_HOST: web.domain,
        DISTRIBUTION_ID: distributionId,
        CONNECTION_GROUP_ID: connectionGroupId,
        TENANT_TAG_KEY: HOSTS_TENANT_TAG.key,
        TENANT_TAG_VALUE: HOSTS_TENANT_TAG.value,
      },
    });
    grantTableReads(fn, table);
    grantScopedWrites(fn, table, HOSTS_WRITES);
    this.grantTenants(fn);
    new events.Rule(this, 'DomainHostsSchedule', {
      ruleName: DOMAIN_HOSTS_RULE_NAME,
      description: "Runs the check of the hosted domains' own names",
      schedule: events.Schedule.rate(CHECK_EVERY),
      // The next round does what a failed one left.
      targets: [new targets.LambdaFunction(fn, { retryAttempts: 0 })],
    });
    alarmOnErrors(this, fn, DOMAIN_HOSTS_FUNCTION_NAME, alarmTopic, "the hosted domains' own names are not set up", EVERY_5_MINUTES_ALARM);
  }

  /**
   * The account's CloudFront is shared: only tenants with the project's tag are
   * created, changed or deleted. IAM cannot tell a tag on a new tenant from one
   * on a tenant that exists, so another workload's tenant could still be given
   * the tag; nothing else could (ADR-018).
   */
  private grantTenants(fn: lambda.Function): void {
    const tenants = this.formatArn({
      service: 'cloudfront',
      region: '',
      resource: 'distribution-tenant',
      resourceName: '*',
      arnFormat: ArnFormat.SLASH_RESOURCE_NAME,
    });
    const withTheTag = {
      StringEquals: { [`aws:RequestTag/${HOSTS_TENANT_TAG.key}`]: HOSTS_TENANT_TAG.value },
      'ForAllValues:StringEquals': { 'aws:TagKeys': [HOSTS_TENANT_TAG.key] },
    };
    fn.addToRolePolicy(new iam.PolicyStatement({ actions: ['cloudfront:ListDistributionTenants'], resources: ['*'] }));
    // Creating one has no resource to name.
    fn.addToRolePolicy(
      new iam.PolicyStatement({ actions: ['cloudfront:CreateDistributionTenant'], resources: ['*'], conditions: withTheTag }),
    );
    fn.addToRolePolicy(new iam.PolicyStatement({ actions: ['cloudfront:TagResource'], resources: [tenants], conditions: withTheTag }));
    fn.addToRolePolicy(
      new iam.PolicyStatement({
        actions: [
          'cloudfront:GetDistributionTenant',
          'cloudfront:GetManagedCertificateDetails',
          'cloudfront:UpdateDistributionTenant',
          'cloudfront:DeleteDistributionTenant',
        ],
        resources: [tenants],
        conditions: { StringEquals: { [`aws:ResourceTag/${HOSTS_TENANT_TAG.key}`]: HOSTS_TENANT_TAG.value } },
      }),
    );
    // CloudFront asks for a tenant's certificate with the caller's permissions;
    // the function itself can ask for none.
    fn.addToRolePolicy(
      new iam.PolicyStatement({
        actions: ['acm:RequestCertificate', 'acm:DescribeCertificate'],
        resources: ['*'],
        conditions: { StringEquals: { 'aws:CalledViaLast': 'cloudfront.amazonaws.com' } },
      }),
    );
  }
}
