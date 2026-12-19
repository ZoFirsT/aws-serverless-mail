import * as path from 'node:path';
import { App, CliCredentialsStackSynthesizer, Stack } from 'aws-cdk-lib';
import { Template } from 'aws-cdk-lib/assertions';
import { describe, expect, it } from 'vitest';
import { buildApp, STACK_IDS } from '../lib/app';
import { CdkGuardStack, PROJECT_ROLE_PATTERNS, UNSCOPED_SERVICES } from '../lib/cdk-guard-stack';
import { parseConfig } from '../lib/config';
import { CDK_BOUNDARY_POLICY_NAME, CDK_EXECUTION_POLICY_NAME } from '../lib/names';

const ENV = { account: '123456789012', region: 'ap-southeast-1' };

/** CI deploys with a web host, which MailHosts needs. */
const WEB: Record<string, string> = {
  webDomain: 'webmail.example.net',
  webCertificateArn: 'arn:aws:acm:us-east-1:123456789012:certificate/0b5c5e5e-1111-4222-8333-944455556666',
};

type Statement = {
  Sid: string;
  Effect: string;
  Action: string | string[];
  Resource?: unknown;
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

/** Resolves Fn::Join with this stack's partition, region and account. */
const resolve = (v: unknown): unknown => {
  if (Array.isArray(v)) return v.map(resolve);
  if (v && typeof v === 'object') {
    const o = v as Record<string, unknown>;
    if ('Fn::Join' in o) {
      const [sep, parts] = o['Fn::Join'] as [string, unknown[]];
      return parts.map(resolve).join(sep);
    }
    if ('Ref' in o) return ({ 'AWS::Partition': 'aws', 'AWS::Region': ENV.region, 'AWS::AccountId': ENV.account } as Record<string, string>)[o.Ref as string];
    return Object.fromEntries(Object.entries(o).map(([k, x]) => [k, resolve(x)]));
  }
  return v;
};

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
    buildApp(app, parseConfig((key) => ({ alertEmail: 'ops@example.com', ...WEB })[key]), ENV.account, {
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
    const execution = () => statementsOf(Template.fromStack(build()), CDK_EXECUTION_POLICY_NAME);

    it('is an allowlist: it never allows every action', () => {
      for (const s of boundary().filter((s) => s.Effect === 'Allow')) {
        expect(actionsOf(s)).not.toContain('*');
      }
    });

    it('allows everything the execution policy allows, so the execution role keeps its policy', () => {
      const boundaryJson = boundary().map((s) => JSON.stringify(s));
      for (const s of execution()) {
        expect(boundaryJson).toContain(JSON.stringify(s));
      }
    });

    it('lets roles ask for certificates only where CloudFront takes them from, and the execution role not at all', () => {
      const request = bySid(boundary(), 'DomainHostsRequestCertificates');
      expect(actionsOf(request)).toEqual(['acm:RequestCertificate']);
      expect(request.Condition).toEqual({ StringEquals: { 'aws:RequestedRegion': 'us-east-1' } });
      expect(execution().flatMap(actionsOf)).not.toContain('acm:RequestCertificate');
    });

    it('lets roles assume only the deploy and file-publishing bootstrap roles: never execution, lookup or image publishing', () => {
      const assume = boundary().filter((s) => s.Effect === 'Allow' && actionsOf(s).some((a) => a.startsWith('sts:')));
      expect(assume.map((s) => s.Sid)).toEqual(['GithubDeployAssumesBootstrapRoles']);
      const resources = JSON.stringify(assume[0]?.Resource);
      for (const kind of ['deploy', 'file-publishing']) {
        expect(resources).toContain(`cdk-hnb659fds-${kind}-role-`);
      }
      for (const kind of ['cfn-exec', 'lookup', 'image-publishing']) {
        expect(resources).not.toContain(`${kind}-role`);
      }
    });

    it('denies Organizations, Identity Center, account settings, sharing, root sessions and IAM users', () => {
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
          'ram:*',
          'sts:AssumeRoot',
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

    it('denies stopping, changing or deleting a trail, and any use of the audit bucket', () => {
      const trail = bySid(boundary(), 'DenyChangingTheAuditTrail');
      expect(trail.Effect).toBe('Deny');
      expect(actionsOf(trail).sort()).toEqual([
        'cloudtrail:DeleteEventDataStore',
        'cloudtrail:DeleteTrail',
        'cloudtrail:PutEventSelectors',
        'cloudtrail:PutInsightSelectors',
        'cloudtrail:RemoveTags',
        'cloudtrail:StopLogging',
        'cloudtrail:UpdateTrail',
      ]);
      expect(trail.Resource).toBe('*');
      const bucket = bySid(boundary(), 'DenyTheAuditBucket');
      expect([bucket.Effect, actionsOf(bucket)]).toEqual(['Deny', ['s3:*']]);
      expect(listOf(resolve(bucket.Resource))).toEqual([
        'arn:aws:s3:::aws-serverless-mail-audit-123456789012-ap-southeast-1',
        'arn:aws:s3:::aws-serverless-mail-audit-123456789012-ap-southeast-1/*',
      ]);
    });

    it('denies removing a boundary', () => {
      const deny = bySid(boundary(), 'DenyRemovingBoundaries');
      expect(deny.Effect).toBe('Deny');
      expect(actionsOf(deny)).toContain('iam:DeleteRolePermissionsBoundary');
    });

    it('allows no change to any managed policy, these two included', () => {
      const writes = boundary()
        .filter((s) => s.Effect === 'Allow')
        .flatMap(actionsOf)
        .filter((a) => /^iam:(CreatePolicy|DeletePolicy|SetDefaultPolicyVersion|TagPolicy)/.test(a));
      expect(writes).toEqual([]);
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

    it('allows whole services on any resource only for the unscoped ones', () => {
      const unscoped = new Set<string>(UNSCOPED_SERVICES);
      for (const s of execution().filter((s) => s.Resource === '*')) {
        const whole = actionsOf(s).filter((a) => a.endsWith(':*')).map((a) => a.split(':')[0] ?? '');
        expect(whole.filter((service) => !unscoped.has(service)), s.Sid).toEqual([]);
      }
    });

    it('names project resources with the ARN form each service uses', () => {
      const arns = (Template.fromStack(build()).toJSON() as unknown as { Resources: Record<string, unknown> }).Resources;
      const text = JSON.stringify(resolve(arns));
      const acct = `${ENV.region}:${ENV.account}`;
      for (const arn of [
        `arn:aws:lambda:${acct}:function:aws-serverless-mail-*`,
        `arn:aws:lambda:${acct}:layer:*`,
        `arn:aws:lambda:${acct}:event-source-mapping:*`,
        `arn:aws:logs:${acct}:log-group:/aws/lambda/aws-serverless-mail-*`,
        `arn:aws:logs:${acct}:log-group:/aws/vendedlogs/aws-serverless-mail-*`,
        `arn:aws:dynamodb:${acct}:table/aws-serverless-mail-*`,
        `arn:aws:sqs:${acct}:aws-serverless-mail-*`,
        `arn:aws:sns:${acct}:aws-serverless-mail-*`,
        `arn:aws:events:${acct}:rule/aws-serverless-mail-*`,
        'arn:aws:s3:::aws-serverless-mail-*',
        `arn:aws:ssm:${acct}:parameter/mail/*`,
        `arn:aws:ssm:${acct}:parameter/cdk-bootstrap/hnb659fds/version`,
        `arn:aws:s3:::cdk-hnb659fds-assets-${ENV.account}-${ENV.region}/*`,
        `arn:aws:iam::${ENV.account}:role/Mail*`,
        `arn:aws:iam::${ENV.account}:role/aws-serverless-mail-*`,
        `arn:aws:iam::${ENV.account}:policy/aws-serverless-mail-cdk-boundary`,
        `arn:aws:iam::${ENV.account}:oidc-provider/token.actions.githubusercontent.com`,
      ]) {
        expect(text, arn).toContain(JSON.stringify(arn));
      }
      expect(text).not.toMatch(/function\/|log-group\/|layer\/|event-source-mapping\//);
    });

    it('changes only project roles that carry the boundary, and passes them only to Lambda', () => {
      const bounded = bySid(execution(), 'ChangeBoundedProjectRoles');
      expect(actionsOf(bounded)).toEqual(expect.arrayContaining(['iam:CreateRole', 'iam:PutRolePolicy', 'iam:AttachRolePolicy']));
      expect(JSON.stringify(bounded.Condition?.StringEquals?.['iam:PermissionsBoundary'])).toContain(
        `:policy/${CDK_BOUNDARY_POLICY_NAME}`,
      );
      const pass = bySid(execution(), 'PassProjectRolesToLambda');
      expect(pass.Condition).toEqual({ StringEquals: { 'iam:PassedToService': 'lambda.amazonaws.com' } });
      for (const sid of ['ChangeBoundedProjectRoles', 'ManageProjectRoles', 'PassProjectRolesToLambda']) {
        expect(listOf(bySid(execution(), sid).Resource)).toHaveLength(PROJECT_ROLE_PATTERNS.length);
      }
      const roleSids = new Set(['ChangeBoundedProjectRoles', 'ManageProjectRoles', 'PassProjectRolesToLambda']);
      for (const s of execution().filter((s) => !roleSids.has(s.Sid))) {
        expect(actionsOf(s).filter((a) => /^iam:\w*Role/.test(a)), s.Sid).toEqual([]);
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

  it("lets every role keep the services its own policies use, so the boundary breaks nothing at run time", () => {
    const boundary = statementsOf(Template.fromStack(build()), CDK_BOUNDARY_POLICY_NAME);
    const allowed = new Set(
      boundary.filter((s) => s.Effect === 'Allow').flatMap(actionsOf).map((a) => a.split(':')[0]),
    );
    const used = new Set<string>();
    for (const { template } of appStacks()) {
      for (const policy of Object.values(template.findResources('AWS::IAM::Policy'))) {
        for (const statement of policy.Properties.PolicyDocument.Statement as Statement[]) {
          for (const action of actionsOf(statement)) used.add(action.split(':')[0] ?? '');
        }
      }
    }
    expect(used.size).toBeGreaterThan(5);
    expect([...used].filter((service) => !allowed.has(service))).toEqual([]);
  });

  it('names every role so the project patterns match it', () => {
    for (const { stack, template } of appStacks()) {
      for (const role of Object.values(template.findResources('AWS::IAM::Role'))) {
        const name = role.Properties.RoleName as string | undefined;
        // CloudFormation names an unnamed role <stack name>-<logical id>-<suffix>.
        const effective = name ?? `${stack.stackName}-x`;
        // Each pattern is a prefix with one trailing wildcard, as IAM reads it.
        const matches = PROJECT_ROLE_PATTERNS.some((p) =>
          p.endsWith('*') ? effective.startsWith(p.slice(0, -1)) : effective === p,
        );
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
