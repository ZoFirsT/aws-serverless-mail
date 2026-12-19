import { CliCredentialsStackSynthesizer, Stack, type StackProps } from 'aws-cdk-lib';
import { Effect, ManagedPolicy, PolicyStatement } from 'aws-cdk-lib/aws-iam';
import type { Construct } from 'constructs';
import { PROJECT_NAME } from './config';
import { CDK_BOUNDARY_POLICY_NAME, CDK_EXECUTION_POLICY_NAME } from './names';

/**
 * Names of every role the app's stacks create: CloudFormation names an
 * unnamed role after its stack (Mail…), and named roles use the project prefix.
 */
export const PROJECT_ROLE_PATTERNS = ['Mail*', `${PROJECT_NAME}-*`] as const;

/** Services the app's CloudFormation resources use (test/cdk-guard-stack.test.ts keeps this complete). */
const APP_SERVICES = [
  'apigateway',
  'budgets',
  'cloudfront',
  'cloudwatch',
  'cognito-idp',
  'dynamodb',
  'events',
  'lambda',
  'logs',
  's3',
  'ses',
  'sns',
  'sqs',
  'ssm',
] as const;

const ROLE_ACTIONS = [
  'iam:CreateRole',
  'iam:DeleteRole',
  'iam:GetRole',
  'iam:UpdateRole',
  'iam:UpdateRoleDescription',
  'iam:UpdateAssumeRolePolicy',
  'iam:TagRole',
  'iam:UntagRole',
  'iam:ListRoleTags',
  'iam:PutRolePolicy',
  'iam:GetRolePolicy',
  'iam:DeleteRolePolicy',
  'iam:ListRolePolicies',
  'iam:AttachRolePolicy',
  'iam:DetachRolePolicy',
  'iam:ListAttachedRolePolicies',
  'iam:PutRolePermissionsBoundary',
  'iam:PassRole',
];

const GITHUB_OIDC_HOST = 'token.actions.githubusercontent.com';

/**
 * Limits what `cdk deploy` can do in this account (#35). Before it, the CDK
 * CloudFormation execution role had AdministratorAccess in the Organizations
 * management account, so any stack could make itself an admin.
 *
 * - The execution policy is the role's only policy: the services the app
 *   uses, and IAM changes to the project's roles and GitHub OIDC provider.
 * - The boundary caps the execution role and, through PermissionsBoundary
 *   in lib/app.ts, every role it creates. No role it makes can do more than
 *   the boundary allows, drop the boundary, act on Organizations, Identity
 *   Center or IAM users, or change any IAM role or policy outside the project,
 *   these two policies included.
 *
 * `cdk bootstrap` is then run with both (docs/deployment.md). Like MailAccess,
 * this stack is deployed only with direct admin credentials, so the roles it
 * limits cannot change it.
 */
export class CdkGuardStack extends Stack {
  constructor(scope: Construct, id: string, props: StackProps) {
    super(scope, id, { ...props, synthesizer: new CliCredentialsStackSynthesizer(), terminationProtection: true });

    const projectRoles = PROJECT_ROLE_PATTERNS.map((pattern) =>
      this.formatArn({ service: 'iam', region: '', resource: 'role', resourceName: pattern }),
    );
    const githubOidcProvider = this.formatArn({
      service: 'iam',
      region: '',
      resource: 'oidc-provider',
      resourceName: GITHUB_OIDC_HOST,
    });
    const boundaryArn = this.formatArn({ service: 'iam', region: '', resource: 'policy', resourceName: CDK_BOUNDARY_POLICY_NAME });

    new ManagedPolicy(this, 'Boundary', {
      managedPolicyName: CDK_BOUNDARY_POLICY_NAME,
      description: 'aws-serverless-mail: boundary on the CDK execution role and every role it creates (#35)',
      statements: [
        new PolicyStatement({ sid: 'AllowWithinTheBoundary', actions: ['*'], resources: ['*'] }),
        new PolicyStatement({
          sid: 'DenyAccountAndIdentityAdmin',
          effect: Effect.DENY,
          actions: [
            'organizations:*',
            'sso:*',
            'sso-directory:*',
            'identitystore:*',
            'account:*',
            'iam:CreateUser',
            'iam:CreateAccessKey',
            'iam:CreateLoginProfile',
            'iam:UpdateLoginProfile',
            'iam:AttachUserPolicy',
            'iam:PutUserPolicy',
            'iam:AddUserToGroup',
            'iam:CreateAccountAlias',
            'iam:DeleteAccountAlias',
            'iam:UpdateAccountPasswordPolicy',
            'iam:DeleteAccountPasswordPolicy',
          ],
          resources: ['*'],
        }),
        new PolicyStatement({
          sid: 'DenyRolesWithoutThisBoundary',
          effect: Effect.DENY,
          actions: ['iam:CreateRole', 'iam:PutRolePermissionsBoundary'],
          resources: ['*'],
          conditions: { StringNotEquals: { 'iam:PermissionsBoundary': boundaryArn } },
        }),
        new PolicyStatement({
          sid: 'DenyRemovingBoundaries',
          effect: Effect.DENY,
          actions: ['iam:DeleteRolePermissionsBoundary', 'iam:DeleteUserPermissionsBoundary'],
          resources: ['*'],
        }),
        new PolicyStatement({
          sid: 'DenyIamWritesOutsideTheProject',
          effect: Effect.DENY,
          actions: [
            ...ROLE_ACTIONS.filter((action) => !/^iam:(Get|List)/.test(action)),
            'iam:CreatePolicy',
            'iam:CreatePolicyVersion',
            'iam:DeletePolicy',
            'iam:DeletePolicyVersion',
            'iam:SetDefaultPolicyVersion',
            'iam:TagPolicy',
            'iam:UntagPolicy',
          ],
          notResources: [...projectRoles, githubOidcProvider],
        }),
      ],
    });

    new ManagedPolicy(this, 'Execution', {
      managedPolicyName: CDK_EXECUTION_POLICY_NAME,
      description: 'aws-serverless-mail: what CloudFormation may do for cdk deploy (#35)',
      statements: [
        new PolicyStatement({
          sid: 'DeployAppServices',
          actions: [...APP_SERVICES.map((service) => `${service}:*`), 'acm:DescribeCertificate', 'acm:ListCertificates'],
          resources: ['*'],
        }),
        new PolicyStatement({ sid: 'ManageProjectRoles', actions: ROLE_ACTIONS, resources: projectRoles }),
        new PolicyStatement({
          sid: 'ManageGithubOidcProvider',
          actions: [
            'iam:CreateOpenIDConnectProvider',
            'iam:DeleteOpenIDConnectProvider',
            'iam:GetOpenIDConnectProvider',
            'iam:UpdateOpenIDConnectProviderThumbprint',
            'iam:AddClientIDToOpenIDConnectProvider',
            'iam:RemoveClientIDFromOpenIDConnectProvider',
            'iam:TagOpenIDConnectProvider',
            'iam:UntagOpenIDConnectProvider',
          ],
          resources: [githubOidcProvider],
        }),
        new PolicyStatement({
          sid: 'ReadManagedPolicies',
          actions: ['iam:GetPolicy', 'iam:GetPolicyVersion', 'iam:ListPolicyVersions'],
          resources: ['*'],
        }),
      ],
    });
  }
}
