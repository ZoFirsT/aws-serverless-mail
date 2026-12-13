import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { describe, expect, it } from 'vitest';
import { AccessStack } from '../lib/access-stack';

const ENV = { account: '123456789012', region: 'ap-southeast-1' };
const INSTANCE_ARN = 'arn:aws:sso:::instance/ssoins-1234567890abcdef';
const IDENTITY_STORE_ID = 'd-1234567890';

function synth(): Template {
  const app = new App();
  const stack = new AccessStack(app, 'TestAccess', {
    env: ENV,
    instanceArn: INSTANCE_ARN,
    identityStoreId: IDENTITY_STORE_ID,
  });
  return Template.fromStack(stack);
}

type Statement = {
  Sid: string;
  Effect: string;
  Action: string | string[];
  Resource: unknown;
  Condition?: unknown;
};

function operatorStatements(template: Template): Statement[] {
  const sets = template.findResources('AWS::SSO::PermissionSet', {
    Properties: { Name: 'aws-serverless-mail-operator' },
  });
  const [operator] = Object.values(sets);
  return operator?.Properties.InlinePolicy.Statement as Statement[];
}

function actionsOf(statement: Statement): string[] {
  return Array.isArray(statement.Action) ? statement.Action : [statement.Action];
}

describe('AccessStack', () => {
  it('creates the owners group in the Identity Center directory', () => {
    const template = synth();

    template.hasResourceProperties('AWS::IdentityStore::Group', {
      IdentityStoreId: IDENTITY_STORE_ID,
      DisplayName: 'aws-serverless-mail-owners',
    });
  });

  it('creates an operator permission set for daily work with an 8-hour session', () => {
    const template = synth();

    template.hasResourceProperties('AWS::SSO::PermissionSet', {
      InstanceArn: INSTANCE_ARN,
      Name: 'aws-serverless-mail-operator',
      SessionDuration: 'PT8H',
      ManagedPolicies: ['arn:aws:iam::aws:policy/ReadOnlyAccess'],
    });
  });

  it('creates a break-glass admin permission set with a 1-hour session', () => {
    const template = synth();

    template.hasResourceProperties('AWS::SSO::PermissionSet', {
      Name: 'aws-serverless-mail-admin',
      SessionDuration: 'PT1H',
      ManagedPolicies: ['arn:aws:iam::aws:policy/AdministratorAccess'],
    });
  });

  it('lets the operator deploy only through the CDK bootstrap roles', () => {
    const template = synth();

    const deploy = operatorStatements(template).find((s) => s.Sid === 'DeployThroughCdk');

    expect(deploy?.Action).toBe('sts:AssumeRole');
    expect(JSON.stringify(deploy?.Resource)).toContain(':role/cdk-hnb659fds-*-role-123456789012-ap-southeast-1');
  });

  it('limits operator writes to resources named after the project', () => {
    const template = synth();

    const writes = operatorStatements(template).find((s) => s.Sid === 'OperateProjectResources');
    const resources = writes?.Resource as unknown[];

    expect(resources.length).toBeGreaterThan(0);
    for (const resource of resources) {
      expect(JSON.stringify(resource)).toContain('aws-serverless-mail-');
    }
  });

  it('limits Cognito admin actions to user pools tagged with the project', () => {
    const template = synth();

    const cognito = operatorStatements(template).find((s) => s.Sid === 'ManageProjectUsers');

    expect(actionsOf(cognito as Statement).every((a) => a.startsWith('cognito-idp:Admin'))).toBe(true);
    expect(cognito?.Condition).toEqual({ StringEquals: { 'aws:ResourceTag/Project': 'aws-serverless-mail' } });
  });

  it('never gives the operator wildcard actions or IAM writes', () => {
    const template = synth();

    const actions = operatorStatements(template).flatMap(actionsOf);

    expect(actions).not.toContain('*');
    expect(actions.some((a) => a.endsWith(':*'))).toBe(false);
    expect(actions.some((a) => a.startsWith('iam:'))).toBe(false);
  });

  it('assigns both permission sets to the owners group on this account', () => {
    const template = synth();

    template.resourceCountIs('AWS::SSO::Assignment', 2);
    template.hasResourceProperties('AWS::SSO::Assignment', {
      InstanceArn: INSTANCE_ARN,
      PrincipalType: 'GROUP',
      PrincipalId: { 'Fn::GetAtt': [Match.stringLikeRegexp('OwnersGroup'), 'GroupId'] },
      TargetType: 'AWS_ACCOUNT',
      TargetId: '123456789012',
    });
  });

  it('rejects an invalid instance ARN', () => {
    const app = new App();

    expect(
      () => new AccessStack(app, 'Bad', { env: ENV, instanceArn: 'not-an-arn', identityStoreId: IDENTITY_STORE_ID }),
    ).toThrow(/instanceArn/);
  });

  it('rejects an invalid identity store ID', () => {
    const app = new App();

    expect(
      () => new AccessStack(app, 'Bad', { env: ENV, instanceArn: INSTANCE_ARN, identityStoreId: 'store-1' }),
    ).toThrow(/identityStoreId/);
  });
});
