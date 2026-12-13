import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { describe, expect, it } from 'vitest';
import { GithubOidcStack } from '../lib/github-oidc-stack';

const PREFIX = 'repo:octo-org@1234/mail-repo@5678';
const ENV = { account: '123456789012', region: 'ap-southeast-1' };

function synth(existingProviderArn?: string): Template {
  const app = new App();
  const stack = new GithubOidcStack(app, 'TestGithubOidc', { env: ENV, subjectPrefix: PREFIX, existingProviderArn });
  return Template.fromStack(stack);
}

type Statement = { Effect: string; Action: string | string[]; Resource: unknown };

function roleStatements(template: Template, roleLogicalIdPrefix: string): Statement[] {
  const policies = template.findResources('AWS::IAM::Policy');
  return Object.values(policies)
    .filter((policy) =>
      JSON.stringify(policy.Properties.Roles).includes(roleLogicalIdPrefix),
    )
    .flatMap((policy) => policy.Properties.PolicyDocument.Statement as Statement[]);
}

describe('GithubOidcStack', () => {
  it('creates the GitHub OIDC provider for the STS audience', () => {
    const template = synth();

    template.hasResourceProperties('AWS::IAM::OIDCProvider', {
      Url: 'https://token.actions.githubusercontent.com',
      ClientIdList: ['sts.amazonaws.com'],
    });
  });

  it('lets only the main branch assume the deploy role', () => {
    const template = synth();

    template.hasResourceProperties('AWS::IAM::Role', {
      RoleName: 'aws-serverless-mail-github-deploy',
      MaxSessionDuration: 3600,
      AssumeRolePolicyDocument: {
        Statement: [
          Match.objectLike({
            Action: 'sts:AssumeRoleWithWebIdentity',
            Condition: {
              StringEquals: {
                'token.actions.githubusercontent.com:aud': 'sts.amazonaws.com',
                'token.actions.githubusercontent.com:sub': `${PREFIX}:ref:refs/heads/main`,
              },
            },
          }),
        ],
      },
    });
  });

  it('lets only pull requests assume the diff role', () => {
    const template = synth();

    template.hasResourceProperties('AWS::IAM::Role', {
      RoleName: 'aws-serverless-mail-github-diff',
      AssumeRolePolicyDocument: {
        Statement: [
          Match.objectLike({
            Condition: {
              StringEquals: Match.objectLike({
                'token.actions.githubusercontent.com:sub': `${PREFIX}:pull_request`,
              }),
            },
          }),
        ],
      },
    });
  });

  it('limits the deploy role to assuming CDK bootstrap roles', () => {
    const template = synth();

    const statements = roleStatements(template, 'DeployRole');

    expect(statements).toHaveLength(1);
    expect(statements[0]?.Action).toBe('sts:AssumeRole');
    const resources = JSON.stringify(statements[0]?.Resource);
    for (const kind of ['deploy', 'file-publishing', 'image-publishing']) {
      expect(resources).toContain(`:role/cdk-hnb659fds-${kind}-role-123456789012-ap-southeast-1`);
    }
    expect(resources).not.toContain('*');
  });

  it('gives the diff role read-only template access and no role chaining', () => {
    const template = synth();

    const statements = roleStatements(template, 'DiffRole');
    const actions = statements.flatMap((s) => (Array.isArray(s.Action) ? s.Action : [s.Action]));

    // PR code runs with this role, so it must not reach the broad CDK lookup role.
    expect(actions.sort()).toEqual(
      ['cloudformation:DescribeStacks', 'cloudformation:GetTemplate', 'ssm:GetParameter'].sort(),
    );
  });

  it('never grants wildcard actions or resources', () => {
    const template = synth();

    const statements = [...roleStatements(template, 'DeployRole'), ...roleStatements(template, 'DiffRole')];

    for (const statement of statements) {
      expect(statement.Action).not.toBe('*');
      expect(statement.Resource).not.toBe('*');
    }
  });

  it('reuses an existing OIDC provider instead of creating one', () => {
    const arn = 'arn:aws:iam::123456789012:oidc-provider/token.actions.githubusercontent.com';

    const template = synth(arn);

    template.resourceCountIs('AWS::IAM::OIDCProvider', 0);
    template.hasResourceProperties('AWS::IAM::Role', {
      AssumeRolePolicyDocument: {
        Statement: [Match.objectLike({ Principal: { Federated: arn } })],
      },
    });
  });

  it('exports both role ARNs for the GitHub variables', () => {
    const template = synth();

    template.hasOutput('DeployRoleArn', {});
    template.hasOutput('DiffRoleArn', {});
  });

  it('rejects a malformed subject prefix', () => {
    const app = new App();

    expect(() => new GithubOidcStack(app, 'Bad', { env: ENV, subjectPrefix: 'octo-org/mail-repo' })).toThrow(
      /subjectPrefix/,
    );
  });
});
