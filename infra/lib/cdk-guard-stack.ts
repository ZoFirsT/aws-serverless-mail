import { ArnFormat, CliCredentialsStackSynthesizer, Stack, type StackProps } from 'aws-cdk-lib';
import { Effect, ManagedPolicy, PolicyStatement } from 'aws-cdk-lib/aws-iam';
import type { Construct } from 'constructs';
import { CDK_QUALIFIER, type CdkBootstrapRole, cdkBootstrapRoleArn } from './cdk-bootstrap';
import { PROJECT_NAME } from './config';
import { auditBucketName, CDK_BOUNDARY_POLICY_NAME, CDK_EXECUTION_POLICY_NAME } from './names';

/**
 * Names of every role the app's stacks create: CloudFormation names an
 * unnamed role after its stack (Mail…), and named roles use the project prefix.
 */
export const PROJECT_ROLE_PATTERNS = ['Mail*', `${PROJECT_NAME}-*`] as const;

/** Project resources: every one is named with the prefix (test/app.test.ts). */
const PREFIX = `${PROJECT_NAME}-*`;

/**
 * Services allowed on any resource, because their resources have generated
 * IDs (API, distribution, user pool) or are account settings the app owns
 * (budgets, alarms, SES rule sets). Accepted in ADR-016.
 */
export const UNSCOPED_SERVICES = ['apigateway', 'budgets', 'cloudfront', 'cloudwatch', 'cognito-idp', 'ses'] as const;

/** Role changes that carry iam:PermissionsBoundary: allowed only on roles under the boundary. */
const BOUNDED_ROLE_ACTIONS = [
  'iam:CreateRole',
  'iam:PutRolePermissionsBoundary',
  'iam:PutRolePolicy',
  'iam:DeleteRolePolicy',
  'iam:AttachRolePolicy',
  'iam:DetachRolePolicy',
];

const OTHER_ROLE_ACTIONS = [
  'iam:GetRole',
  'iam:DeleteRole',
  'iam:UpdateRole',
  'iam:UpdateRoleDescription',
  'iam:UpdateAssumeRolePolicy',
  'iam:TagRole',
  'iam:UntagRole',
  'iam:ListRoleTags',
  'iam:GetRolePolicy',
  'iam:ListRolePolicies',
  'iam:ListAttachedRolePolicies',
  'iam:ListInstanceProfilesForRole',
];

const GITHUB_OIDC_HOST = 'token.actions.githubusercontent.com';

/**
 * Bootstrap roles the GitHub deploy role uses; never the execution role. Not
 * lookup (ReadOnlyAccess) or image-publishing: the app has no context lookups
 * or container images.
 */
const ASSUMABLE_BOOTSTRAP_ROLES: CdkBootstrapRole[] = ['deploy', 'file-publishing'];

/**
 * Limits what `cdk deploy` can do in this account (#35, ADR-016). Before it,
 * the CDK CloudFormation execution role had AdministratorAccess in the
 * Organizations management account, so any stack could make itself an admin.
 *
 * - The execution policy is the role's only policy: the app's services, on
 *   the project's resources where they have names, and IAM changes only to
 *   the project's roles that carry the boundary.
 * - The boundary caps the execution role and, through PermissionsBoundary
 *   in lib/app.ts, every role it creates. It allows the same, plus what the
 *   app's roles do at run time, and nothing else: no other role to assume,
 *   no Organizations, Identity Center or IAM users, no role without the
 *   boundary, and no change to either policy.
 *
 * `cdk bootstrap` is then run with both (docs/deployment.md). Like MailAccess,
 * this stack is deployed only with direct admin credentials, so the roles it
 * limits cannot change it.
 */
export class CdkGuardStack extends Stack {
  constructor(scope: Construct, id: string, props: StackProps) {
    super(scope, id, { ...props, synthesizer: new CliCredentialsStackSynthesizer(), terminationProtection: true });

    const deploy = this.deployStatements();
    new ManagedPolicy(this, 'Boundary', {
      managedPolicyName: CDK_BOUNDARY_POLICY_NAME,
      description: 'aws-serverless-mail: boundary on the CDK execution role and every role it creates (#35)',
      statements: [...deploy, ...this.runtimeStatements(), ...this.backstopStatements()],
    });
    new ManagedPolicy(this, 'Execution', {
      managedPolicyName: CDK_EXECUTION_POLICY_NAME,
      description: 'aws-serverless-mail: what CloudFormation may do for cdk deploy (#35)',
      statements: deploy,
    });
  }

  private arn(service: string, resource: string, resourceName?: string, region = this.region): string {
    return this.formatArn({ service, region, resource, resourceName });
  }

  /** Lambda and CloudWatch Logs ARNs put a colon after the resource type: function:name, log-group:/aws/…. */
  private colonArn(service: string, resource: string, resourceName: string): string {
    return this.formatArn({ service, resource, resourceName, arnFormat: ArnFormat.COLON_RESOURCE_NAME });
  }

  private get boundaryArn(): string {
    return this.arn('iam', 'policy', CDK_BOUNDARY_POLICY_NAME, '');
  }

  /** What CloudFormation needs to deploy the app: the execution policy, and part of the boundary. */
  private deployStatements(): PolicyStatement[] {
    const projectRoles = PROJECT_ROLE_PATTERNS.map((pattern) => this.arn('iam', 'role', pattern, ''));
    // Also covers versions and aliases (function:name:qualifier).
    const projectFunctions = [this.colonArn('lambda', 'function', PREFIX)];
    const logGroups = ['/aws/lambda/', '/aws/vendedlogs/'].map((path) =>
      this.colonArn('logs', 'log-group', `${path}${PREFIX}`),
    );
    return [
      new PolicyStatement({
        sid: 'DeployUnscopedServices',
        actions: [...UNSCOPED_SERVICES.map((service) => `${service}:*`), 'acm:DescribeCertificate', 'acm:ListCertificates'],
        resources: ['*'],
      }),
      new PolicyStatement({
        sid: 'ManageProjectResources',
        actions: ['dynamodb:*', 'sqs:*', 'sns:*', 'events:*', 's3:*', 'ssm:*', 'logs:*', 'lambda:*'],
        resources: [
          this.arn('dynamodb', 'table', PREFIX),
          `arn:${this.partition}:sqs:${this.region}:${this.account}:${PREFIX}`,
          `arn:${this.partition}:sns:${this.region}:${this.account}:${PREFIX}`,
          this.arn('events', 'rule', PREFIX),
          `arn:${this.partition}:s3:::${PREFIX}`,
          this.arn('ssm', 'parameter', 'mail/*'),
          ...logGroups,
          ...projectFunctions,
          this.colonArn('lambda', 'layer', '*'),
          this.colonArn('lambda', 'event-source-mapping', '*'),
        ],
      }),
      new PolicyStatement({
        sid: 'MapQueuesToProjectFunctions',
        actions: ['lambda:CreateEventSourceMapping'],
        resources: ['*'],
        conditions: { ArnLike: { 'lambda:FunctionArn': projectFunctions } },
      }),
      new PolicyStatement({
        sid: 'AccountLevelReads',
        actions: [
          'lambda:GetAccountSettings',
          'lambda:ListEventSourceMappings',
          'logs:DescribeLogGroups',
          'ssm:DescribeParameters',
          // HTTP API access logs (MailApi) are set up through log deliveries.
          'logs:CreateLogDelivery',
          'logs:GetLogDelivery',
          'logs:UpdateLogDelivery',
          'logs:DeleteLogDelivery',
          'logs:ListLogDeliveries',
          'logs:PutResourcePolicy',
          'logs:DescribeResourcePolicies',
          'iam:GetPolicy',
          'iam:GetPolicyVersion',
          'iam:ListPolicyVersions',
        ],
        resources: ['*'],
      }),
      new PolicyStatement({
        sid: 'ReadCdkAssetsAndVersion',
        actions: ['s3:GetObject', 's3:GetObjectVersion', 'ssm:GetParameter', 'ssm:GetParameters'],
        resources: [
          `arn:${this.partition}:s3:::cdk-${CDK_QUALIFIER}-assets-${this.account}-${this.region}/*`,
          this.arn('ssm', 'parameter', `cdk-bootstrap/${CDK_QUALIFIER}/version`),
        ],
      }),
      new PolicyStatement({
        sid: 'ChangeBoundedProjectRoles',
        actions: BOUNDED_ROLE_ACTIONS,
        resources: projectRoles,
        conditions: { StringEquals: { 'iam:PermissionsBoundary': this.boundaryArn } },
      }),
      new PolicyStatement({ sid: 'ManageProjectRoles', actions: OTHER_ROLE_ACTIONS, resources: projectRoles }),
      new PolicyStatement({
        sid: 'PassProjectRolesToLambda',
        actions: ['iam:PassRole'],
        resources: projectRoles,
        conditions: { StringEquals: { 'iam:PassedToService': 'lambda.amazonaws.com' } },
      }),
      new PolicyStatement({
        sid: 'ManageGithubOidcProvider',
        actions: [
          'iam:DeleteOpenIDConnectProvider',
          'iam:GetOpenIDConnectProvider',
          'iam:UpdateOpenIDConnectProviderThumbprint',
          'iam:AddClientIDToOpenIDConnectProvider',
          'iam:RemoveClientIDFromOpenIDConnectProvider',
          'iam:TagOpenIDConnectProvider',
          'iam:UntagOpenIDConnectProvider',
        ],
        resources: [this.arn('iam', 'oidc-provider', GITHUB_OIDC_HOST, '')],
      }),
    ];
  }

  /** What the app's own roles do at run time, beyond the deploy statements. */
  private runtimeStatements(): PolicyStatement[] {
    return [
      new PolicyStatement({
        sid: 'GithubDeployAssumesBootstrapRoles',
        actions: ['sts:AssumeRole', 'sts:TagSession'],
        resources: ASSUMABLE_BOOTSTRAP_ROLES.map((kind) => cdkBootstrapRoleArn(this, kind)),
      }),
      new PolicyStatement({
        sid: 'GithubDiffReadsStacks',
        actions: ['cloudformation:DescribeStacks', 'cloudformation:GetTemplate'],
        resources: [this.arn('cloudformation', 'stack', '*')],
      }),
      // CloudFront asks ACM for the certificates of the hosted domains' names
      // (MailHosts), with the role's permissions; no role asks by itself.
      new PolicyStatement({
        sid: 'DomainHostsRequestCertificates',
        actions: ['acm:RequestCertificate'],
        resources: ['*'],
        conditions: { StringEquals: { 'aws:CalledViaLast': 'cloudfront.amazonaws.com' } },
      }),
    ];
  }

  /** Denials that hold even if an allow above is widened by mistake. */
  private backstopStatements(): PolicyStatement[] {
    return [
      new PolicyStatement({
        sid: 'DenyAccountAndIdentityAdmin',
        effect: Effect.DENY,
        actions: [
          'organizations:*',
          'sso:*',
          'sso-directory:*',
          'identitystore:*',
          'account:*',
          'ram:*',
          'sts:AssumeRoot',
          'iam:CreateUser',
          'iam:CreateAccessKey',
          'iam:CreateLoginProfile',
          'iam:CreateOpenIDConnectProvider',
          'iam:CreateSAMLProvider',
        ],
        resources: ['*'],
      }),
      new PolicyStatement({
        sid: 'DenyRolesWithoutThisBoundary',
        effect: Effect.DENY,
        actions: ['iam:CreateRole', 'iam:PutRolePermissionsBoundary'],
        resources: ['*'],
        conditions: { StringNotEquals: { 'iam:PermissionsBoundary': this.boundaryArn } },
      }),
      // The trail records what these roles do (MailAudit): none of them may
      // stop it, narrow it or touch its logs. Creating a trail stays possible
      // for nobody either, as no allow above names cloudtrail.
      new PolicyStatement({
        sid: 'DenyChangingTheAuditTrail',
        effect: Effect.DENY,
        actions: [
          'cloudtrail:StopLogging',
          'cloudtrail:DeleteTrail',
          'cloudtrail:UpdateTrail',
          'cloudtrail:PutEventSelectors',
          'cloudtrail:PutInsightSelectors',
          'cloudtrail:RemoveTags',
          'cloudtrail:DeleteEventDataStore',
        ],
        resources: ['*'],
      }),
      new PolicyStatement({
        sid: 'DenyTheAuditBucket',
        effect: Effect.DENY,
        actions: ['s3:*'],
        resources: [
          `arn:${this.partition}:s3:::${auditBucketName(this.account, this.region)}`,
          `arn:${this.partition}:s3:::${auditBucketName(this.account, this.region)}/*`,
        ],
      }),
      new PolicyStatement({
        sid: 'DenyRemovingBoundaries',
        effect: Effect.DENY,
        actions: ['iam:DeleteRolePermissionsBoundary', 'iam:DeleteUserPermissionsBoundary'],
        resources: ['*'],
      }),
    ];
  }
}
