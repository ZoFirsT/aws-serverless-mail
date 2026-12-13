import { describe, expect, it } from 'vitest';
import { DEFAULT_GITHUB_REPOSITORY, DEFAULT_MONTHLY_BUDGET_USD, parseConfig } from '../lib/config';

const contextOf =
  (values: Record<string, unknown>) =>
  (key: string): unknown =>
    values[key];

describe('parseConfig', () => {
  it('returns defaults when only alertEmail is given', () => {
    const config = parseConfig(contextOf({ alertEmail: 'ops@example.com' }));

    expect(config).toEqual({
      alertEmail: 'ops@example.com',
      monthlyBudgetUsd: DEFAULT_MONTHLY_BUDGET_USD,
      githubRepository: DEFAULT_GITHUB_REPOSITORY,
      existingGithubOidcProviderArn: undefined,
    });
  });

  it('coerces a budget passed as a CLI string', () => {
    const config = parseConfig(contextOf({ alertEmail: 'ops@example.com', monthlyBudgetUsd: '25' }));

    expect(config.monthlyBudgetUsd).toBe(25);
  });

  it('returns a frozen object', () => {
    const config = parseConfig(contextOf({ alertEmail: 'ops@example.com' }));

    expect(Object.isFrozen(config)).toBe(true);
  });

  it('explains how to pass alertEmail when it is missing', () => {
    expect(() => parseConfig(contextOf({}))).toThrow(/-c alertEmail=/);
  });

  it.each(['not-an-email', 'a@b', 'a b@example.com', 42])('rejects alertEmail %s', (alertEmail) => {
    expect(() => parseConfig(contextOf({ alertEmail }))).toThrow(/alertEmail/);
  });

  it.each(['0', '-5', 'abc', '100000'])('rejects monthlyBudgetUsd %s', (monthlyBudgetUsd) => {
    expect(() => parseConfig(contextOf({ alertEmail: 'ops@example.com', monthlyBudgetUsd }))).toThrow(
      /monthlyBudgetUsd/,
    );
  });

  it.each(['no-slash', 'owner/', '/repo', 'owner/repo/extra', 'own er/repo'])(
    'rejects githubRepository %s',
    (githubRepository) => {
      expect(() => parseConfig(contextOf({ alertEmail: 'ops@example.com', githubRepository }))).toThrow(
        /githubRepository/,
      );
    },
  );

  it('accepts an existing GitHub OIDC provider ARN', () => {
    const arn = 'arn:aws:iam::123456789012:oidc-provider/token.actions.githubusercontent.com';

    const config = parseConfig(contextOf({ alertEmail: 'ops@example.com', githubOidcProviderArn: arn }));

    expect(config.existingGithubOidcProviderArn).toBe(arn);
  });

  it('rejects an OIDC provider ARN for another issuer', () => {
    const arn = 'arn:aws:iam::123456789012:oidc-provider/example.com';

    expect(() => parseConfig(contextOf({ alertEmail: 'ops@example.com', githubOidcProviderArn: arn }))).toThrow(
      /githubOidcProviderArn/,
    );
  });
});
