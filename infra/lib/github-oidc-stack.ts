import { CfnOutput, Duration, Stack, type StackProps } from 'aws-cdk-lib';
import * as iam from 'aws-cdk-lib/aws-iam';
import type { Construct } from 'constructs';
import { isGithubSubjectPrefix, PROJECT_NAME } from './config';

const GITHUB_OIDC_HOST = 'token.actions.githubusercontent.com';
const STS_AUDIENCE = 'sts.amazonaws.com';
/** Default qualifier created by `cdk bootstrap`. */
const CDK_QUALIFIER = 'hnb659fds';
const SESSION_DURATION = Duration.hours(1);

export interface GithubOidcStackProps extends StackProps {
  /** OIDC `sub` prefix of the repository whose workflows may assume the roles, e.g. `repo:owner@id/name@id`. */
  readonly subjectPrefix: string;
  /** Reuse the account's GitHub OIDC provider instead of creating one. */
  readonly existingProviderArn?: string | undefined;
}

/**
 * Lets GitHub Actions reach AWS without long-lived access keys.
 * - deploy role: workflows on main only; may only assume the CDK bootstrap roles.
 * - diff role: pull requests only; reads deployed templates for `cdk diff`.
 *
 * Trust conditions compare `sub` exactly (case-sensitive), so `subjectPrefix`
 * must match what GitHub issues for the repository.
 */
export class GithubOidcStack extends Stack {
  public readonly deployRole: iam.Role;
  public readonly diffRole: iam.Role;

  constructor(scope: Construct, id: string, props: GithubOidcStackProps) {
    super(scope, id, props);
    if (!isGithubSubjectPrefix(props.subjectPrefix)) {
      throw new Error(`GithubOidcStack: subjectPrefix must look like "repo:owner@id/name@id": ${props.subjectPrefix}`);
    }

    const providerArn = props.existingProviderArn ?? this.createProvider().oidcProviderArn;

    this.deployRole = new iam.Role(this, 'DeployRole', {
      roleName: `${PROJECT_NAME}-github-deploy`,
      description: 'GitHub Actions on main: cdk deploy through the CDK bootstrap roles',
      assumedBy: githubPrincipal(providerArn, `${props.subjectPrefix}:ref:refs/heads/main`),
      maxSessionDuration: SESSION_DURATION,
    });
    this.deployRole.addToPolicy(
      new iam.PolicyStatement({
        sid: 'AssumeCdkBootstrapRoles',
        actions: ['sts:AssumeRole'],
        resources: [this.cdkRoleArn('*')],
      }),
    );

    this.diffRole = new iam.Role(this, 'DiffRole', {
      roleName: `${PROJECT_NAME}-github-diff`,
      description: 'GitHub Actions on pull requests: read-only cdk diff',
      assumedBy: githubPrincipal(providerArn, `${props.subjectPrefix}:pull_request`),
      maxSessionDuration: SESSION_DURATION,
    });
    this.grantDiff(this.diffRole);

    new CfnOutput(this, 'DeployRoleArn', { value: this.deployRole.roleArn });
    new CfnOutput(this, 'DiffRoleArn', { value: this.diffRole.roleArn });
  }

  private createProvider(): iam.OidcProviderNative {
    return new iam.OidcProviderNative(this, 'GithubProvider', {
      url: `https://${GITHUB_OIDC_HOST}`,
      clientIds: [STS_AUDIENCE],
    });
  }

  /**
   * Pull-request code runs with this role, so it gets only what `cdk diff`
   * needs. It cannot assume the CDK lookup role (ReadOnlyAccess on the whole
   * account); add that only when the app starts using context lookups.
   */
  private grantDiff(role: iam.Role): void {
    role.addToPolicy(
      new iam.PolicyStatement({
        sid: 'ReadDeployedTemplates',
        actions: ['cloudformation:DescribeStacks', 'cloudformation:GetTemplate'],
        resources: [this.formatArn({ service: 'cloudformation', resource: 'stack', resourceName: '*' })],
      }),
    );
    role.addToPolicy(
      new iam.PolicyStatement({
        sid: 'ReadBootstrapVersion',
        actions: ['ssm:GetParameter'],
        resources: [
          this.formatArn({ service: 'ssm', resource: 'parameter', resourceName: `cdk-bootstrap/${CDK_QUALIFIER}/version` }),
        ],
      }),
    );
  }

  /** ARN of a CDK bootstrap role, e.g. cdk-hnb659fds-deploy-role-<account>-<region>. */
  private cdkRoleArn(kind: string): string {
    return this.formatArn({
      service: 'iam',
      region: '',
      resource: 'role',
      resourceName: `cdk-${CDK_QUALIFIER}-${kind}-role-${this.account}-${this.region}`,
    });
  }
}

function githubPrincipal(providerArn: string, subject: string): iam.WebIdentityPrincipal {
  return new iam.WebIdentityPrincipal(providerArn, {
    StringEquals: {
      [`${GITHUB_OIDC_HOST}:aud`]: STS_AUDIENCE,
      [`${GITHUB_OIDC_HOST}:sub`]: subject,
    },
  });
}
