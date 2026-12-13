import { type App, Tags } from 'aws-cdk-lib';
import { AccessStack } from './access-stack';
import { type AppConfig, PROJECT_NAME, REGION } from './config';
import { FoundationStack } from './foundation-stack';
import { GithubOidcStack } from './github-oidc-stack';

export const STACK_IDS = {
  githubOidc: 'MailGithubOidc',
  foundation: 'MailFoundation',
  access: 'MailAccess',
} as const;

/** Adds every stack to `app`. `account` comes from CDK_DEFAULT_ACCOUNT at deploy time. */
export function buildApp(app: App, config: AppConfig, account: string | undefined): void {
  const env = { account, region: REGION };

  new GithubOidcStack(app, STACK_IDS.githubOidc, {
    env,
    description: 'GitHub Actions OIDC roles for aws-serverless-mail',
    subjectPrefix: config.githubSubjectPrefix,
    existingProviderArn: config.existingGithubOidcProviderArn,
  });

  new FoundationStack(app, STACK_IDS.foundation, {
    env,
    description: 'Account guardrails (budgets) for aws-serverless-mail',
    alertEmail: config.alertEmail,
    monthlyBudgetUsd: config.monthlyBudgetUsd,
  });

  if (config.identityCenter) {
    new AccessStack(app, STACK_IDS.access, {
      env,
      description: 'IAM Identity Center group and permission sets for aws-serverless-mail',
      ...config.identityCenter,
    });
  }

  Tags.of(app).add('Project', PROJECT_NAME);
}
