import * as path from 'node:path';
import { App, CliCredentialsStackSynthesizer, Stack } from 'aws-cdk-lib';
import { Template } from 'aws-cdk-lib/assertions';
import { describe, expect, it } from 'vitest';
import { buildApp, STACK_IDS } from '../lib/app';
import { CdkGuardStack, PROJECT_ROLE_PATTERNS } from '../lib/cdk-guard-stack';
import { parseConfig } from '../lib/config';
import { CDK_BOUNDARY_POLICY_NAME, CDK_EXECUTION_POLICY_NAME } from '../lib/names';

const ENV = { account: '123456789012', region: 'ap-southeast-1' };

type Statement = {
  Sid: string;
  Effect: string;
  Action: string | string[];
  Resource?: unknown;
  NotResource?: unknown;
  Condition?: Record<string, Record<string, unknown>>;
};

function build(): CdkGuardStack {
  return new CdkGuardStack(new App(), 'TestGuard', { env: ENV });
}

function statementsOf(template: Template, name: string): Statement[] {
  const [policy] = Object.values(
    template.findResources('AWS::IAM::ManagedPolicy', { Properties: { ManagedPolicyName: name } }),
  );
  expect(policy, `managed policy ${name}`).toBeDefined();
  return policy?.Properties.PolicyDocument.Statement as Statement[];
}

const actionsOf = (s: Statement): string[] => (Array.isArray(s.Action) ? s.Action : [s.Action]);
const listOf = (v: unknown): unknown[] => (Array.isArray(v) ? v : [v]);
const bySid = (statements: Statement[], sid: string): Statement => {
  const found = statements.find((s) => s.Sid === sid);
  expect(found, `statement ${sid}`).toBeDefined();
  return found as Statement;
};

/** Every CDK-deployed stack of the app as CI builds it, with templates; synthesized once. */
let appCache: { stack: Stack; template: Template }[] | undefined;
function appStacks(): { stack: Stack; template: Template }[] {
  if (!appCache) {
    const app = new App({ context: { 'aws:cdk:bundling-stacks': [] } });
    buildApp(app, parseConfig((key) => ({ alertEmail: 'ops@example.com' })[key]), ENV.account, {
      siteDir: path.join(__dirname, 'fixtures', 'site'),
    });
    appCache = app.node.children
      .filter((c): c is Stack => c instanceof Stack)
      .map((stack) => ({ stack, template: Template.fromStack(stack) }));
  }
  return appCache;
}

/** The IAM service prefix CloudFormation needs for a resource type. */
function servicePrefixOf(type: string): string | undefined {
  if (type === 'AWS::CDK::Metadata') return undefined;
  if (type.startsWith('Custom::')) return 'lambda';
  const service = (type.split('::')[1] ?? '').toLowerCase();
  return (
    { apigatewayv2: 'apigateway', cognito: 'cognito-idp', cloudwatch: 'cloudwatch' } as Record<string, string>
  )[service] ?? service;
}

describe('CdkGuardStack (#35)', () => {
  it('is deployed only with direct credentials, never through the roles it limits', () => {
    const stack = build();
    expect(stack.synthesizer).toBeInstanceOf(CliCredentialsStackSynthesizer);
    expect(stack.terminationProtection).toBe(true);
  });

  it('creates no roles of its own', () => {
    Template.fromStack(build()).resourceCountIs('AWS::IAM::Role', 0);
  });

  describe('boundary', () => {
    const boundary = () => statementsOf(Template.fromStack(build()), CDK_BOUNDARY_POLICY_NAME);

    it('denies Organizations, Identity Center, account settings and IAM users', () => {
      const deny = bySid(boundary(), 'DenyAccountAndIdentityAdmin');
      expect(deny.Effect).toBe('Deny');
      expect(deny.Resource).toBe('*');
      expect(actionsOf(deny)).toEqual(
        expect.arrayContaining([
          'organizations:*',
          'sso:*',
          'sso-directory:*',
          'identitystore:*',
          'account:*',
          'iam:CreateUser',
          'iam:CreateAccessKey',
          'iam:CreateLoginProfile',
        ]),
      );
    });

    it('denies creating a role, or setting a boundary, other than itself', () => {
      const deny = bySid(boundary(), 'DenyRolesWithoutThisBoundary');
      expect(deny.Effect).toBe('Deny');
      expect(actionsOf(deny).sort()).toEqual(['iam:CreateRole', 'iam:PutRolePermissionsBoundary']);
      const required = deny.Condition?.StringNotEquals?.['iam:PermissionsBoundary'];
      expect(JSON.stringify(required)).toContain(`:policy/${CDK_BOUNDARY_POLICY_NAME}`);
    });

    it('denies removing a boundary', () => {
      const deny = bySid(boundary(), 'DenyRemovingBoundaries');
      expect(deny.Effect).toBe('Deny');
      expect(actionsOf(deny)).toContain('iam:DeleteRolePermissionsBoundary');
    });

    it('denies IAM writes and PassRole outside the project roles, so neither policy can be changed', () => {
      const deny = bySid(boundary(), 'DenyIamWritesOutsideTheProject');
      expect(deny.Effect).toBe('Deny');
      expect(deny.Resource).toBeUndefined();
      const notResource = listOf(deny.NotResource).map((r) => JSON.stringify(r));
      for (const pattern of PROJECT_ROLE_PATTERNS) {
        expect(notResource.some((r) => r.includes(`:role/${pattern}`))).toBe(true);
      }
      expect(notResource.some((r) => r.includes('policy/'))).toBe(false);
      expect(actionsOf(deny)).toEqual(
        expect.arrayContaining(['iam:PassRole', 'iam:CreatePolicyVersion', 'iam:SetDefaultPolicyVersion', 'iam:AttachRolePolicy', 'iam:UpdateAssumeRolePolicy']),
      );
    });
  });

  describe('execution policy', () => {
    const execution = () => statementsOf(Template.fromStack(build()), CDK_EXECUTION_POLICY_NAME);

    it('allows only Allow statements, and no wildcard action', () => {
      for (const s of execution()) {
        expect(s.Effect).toBe('Allow');
        expect(actionsOf(s)).not.toContain('*');
        expect(actionsOf(s).filter((a) => a.startsWith('iam:') && a.endsWith('*'))).toEqual([]);
      }
    });

    it('allows a service for every resource type the app deploys', () => {
      const allowed = new Set(execution().flatMap(actionsOf).map((a) => a.split(':')[0]));
      const needed = new Set(
        appStacks()
          .flatMap(({ template }) => Object.values(template.toJSON().Resources ?? {}))
          .map((r) => servicePrefixOf((r as { Type: string }).Type))
          .filter((s): s is string => s !== undefined),
      );
      expect([...needed].filter((s) => !allowed.has(s))).toEqual([]);
    });

    it('limits IAM role changes to the project roles', () => {
      const roles = bySid(execution(), 'ManageProjectRoles');
      const resources = listOf(roles.Resource).map((r) => JSON.stringify(r));
      expect(resources).toHaveLength(PROJECT_ROLE_PATTERNS.length);
      expect(actionsOf(roles)).toContain('iam:PassRole');
      for (const s of execution().filter((s) => s.Sid !== 'ManageProjectRoles')) {
        expect(actionsOf(s).filter((a) => /^iam:(Create|Put|Attach|Pass|Update|Delete)/.test(a) && a.includes('Role'))).toEqual([]);
      }
    });
  });
});

describe('the app under the guard', () => {
  it('puts the boundary on every role CloudFormation creates', () => {
    let roles = 0;
    for (const { stack, template } of appStacks()) {
      for (const [id, role] of Object.entries(template.findResources('AWS::IAM::Role'))) {
        roles += 1;
        expect(JSON.stringify(role.Properties.PermissionsBoundary), `${stack.node.id}/${id}`).toContain(
          `:policy/${CDK_BOUNDARY_POLICY_NAME}`,
        );
      }
    }
    expect(roles).toBeGreaterThan(10);
  });

  it('names every role so the project patterns match it', () => {
    for (const { stack, template } of appStacks()) {
      for (const role of Object.values(template.findResources('AWS::IAM::Role'))) {
        const name = role.Properties.RoleName as string | undefined;
        // CloudFormation names an unnamed role <stack name>-<logical id>-<suffix>.
        const effective = name ?? `${stack.stackName}-x`;
        const matches = PROJECT_ROLE_PATTERNS.some((p) => effective.startsWith(p.replace('*', '')));
        expect(matches, effective).toBe(true);
      }
    }
  });

  it('is left out of the app unless asked for, like MailAccess', () => {
    expect(appStacks().map(({ stack }) => stack.node.id)).not.toContain(STACK_IDS.cdkGuard);
    const app = new App({ context: { 'aws:cdk:bundling-stacks': [] } });
    buildApp(app, parseConfig((key) => ({ alertEmail: 'ops@example.com', cdkGuard: 'true' })[key]), ENV.account, {
      siteDir: path.join(__dirname, 'fixtures', 'site'),
    });
    expect(app.node.children.map((c) => c.node.id)).toContain(STACK_IDS.cdkGuard);
  });
});
