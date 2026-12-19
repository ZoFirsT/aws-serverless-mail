import { describe, expect, it } from 'vitest';
import { DEFAULT_GITHUB_SUBJECT_PREFIX, DEFAULT_MONTHLY_BUDGET_USD, parseConfig } from '../lib/config';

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
      githubSubjectPrefix: DEFAULT_GITHUB_SUBJECT_PREFIX,
      existingGithubOidcProviderArn: undefined,
      identityCenter: undefined,
      authMailFrom: undefined,
      web: undefined,
      cdkGuard: false,
      audit: false,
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

  it('defaults to the immutable OIDC subject of this repository', () => {
    // GitHub's immutable subject adds owner and repository IDs, so a deleted and
    // re-created repository with the same name cannot assume the roles.
    expect(DEFAULT_GITHUB_SUBJECT_PREFIX).toBe('repo:ZoFirsT@93702985/aws-serverless-mail@1494556135');
  });

  it.each(['repo:octo@1/mail@2', 'repo:octo/mail'])('accepts githubSubjectPrefix %s', (githubSubjectPrefix) => {
    const config = parseConfig(contextOf({ alertEmail: 'ops@example.com', githubSubjectPrefix }));

    expect(config.githubSubjectPrefix).toBe(githubSubjectPrefix);
  });

  it.each(['octo/mail', 'repo:octo', 'repo:octo/mail:ref', 'repo:octo@x/mail', 'repo:o ct/mail', 42])(
    'rejects githubSubjectPrefix %s',
    (githubSubjectPrefix) => {
      expect(() => parseConfig(contextOf({ alertEmail: 'ops@example.com', githubSubjectPrefix }))).toThrow(
        /githubSubjectPrefix/,
      );
    },
  );

  it('accepts an existing GitHub OIDC provider ARN', () => {
    const arn = 'arn:aws:iam::123456789012:oidc-provider/token.actions.githubusercontent.com';

    const config = parseConfig(contextOf({ alertEmail: 'ops@example.com', githubOidcProviderArn: arn }));

    expect(config.existingGithubOidcProviderArn).toBe(arn);
  });

  it('reads Identity Center settings when both are given', () => {
    const config = parseConfig(
      contextOf({
        alertEmail: 'ops@example.com',
        identityCenterInstanceArn: 'arn:aws:sso:::instance/ssoins-1234567890abcdef',
        identityStoreId: 'd-1234567890',
      }),
    );

    expect(config.identityCenter).toEqual({
      instanceArn: 'arn:aws:sso:::instance/ssoins-1234567890abcdef',
      identityStoreId: 'd-1234567890',
    });
  });

  it('treats empty Identity Center values from CI variables as not configured', () => {
    const config = parseConfig(
      contextOf({ alertEmail: 'ops@example.com', identityCenterInstanceArn: '', identityStoreId: '' }),
    );

    expect(config.identityCenter).toBeUndefined();
  });

  it.each([
    { identityCenterInstanceArn: 'arn:aws:sso:::instance/ssoins-1234567890abcdef' },
    { identityStoreId: 'd-1234567890' },
  ])('requires both Identity Center values: %o', (values) => {
    expect(() => parseConfig(contextOf({ alertEmail: 'ops@example.com', ...values }))).toThrow(/identityCenter/);
  });

  it.each([
    { identityCenterInstanceArn: 'arn:aws:iam::123456789012:role/x', identityStoreId: 'd-1234567890' },
    { identityCenterInstanceArn: 'arn:aws:sso:::instance/ssoins-1234567890abcdef', identityStoreId: 'store' },
  ])('rejects malformed Identity Center values: %o', (values) => {
    expect(() => parseConfig(contextOf({ alertEmail: 'ops@example.com', ...values }))).toThrow(/identity/i);
  });

  it('rejects an OIDC provider ARN for another issuer', () => {
    const arn = 'arn:aws:iam::123456789012:oidc-provider/example.com';

    expect(() => parseConfig(contextOf({ alertEmail: 'ops@example.com', githubOidcProviderArn: arn }))).toThrow(
      /githubOidcProviderArn/,
    );
  });

  it('reads authMailFrom in lower case', () => {
    const config = parseConfig(contextOf({ alertEmail: 'ops@example.com', authMailFrom: 'No-Reply@Example.net' }));

    expect(config.authMailFrom).toBe('no-reply@example.net');
  });

  it('treats an empty authMailFrom from an unset CI secret as not configured', () => {
    const config = parseConfig(contextOf({ alertEmail: 'ops@example.com', authMailFrom: '' }));

    expect(config.authMailFrom).toBeUndefined();
  });

  it.each(['no-reply', 'a@b', 'a b@example.net', 'a@b@example.net', 42])('rejects authMailFrom %s', (authMailFrom) => {
    expect(() => parseConfig(contextOf({ alertEmail: 'ops@example.com', authMailFrom }))).toThrow(/authMailFrom/);
  });

  const CERT = 'arn:aws:acm:us-east-1:123456789012:certificate/0b5c5e5e-1111-4222-8333-944455556666';

  it('reads the web domain in lower case with its us-east-1 certificate', () => {
    const config = parseConfig(contextOf({ alertEmail: 'ops@example.com', webDomain: 'Portal.Example.net', webCertificateArn: CERT }));

    expect(config.web).toEqual({ domain: 'portal.example.net', certificateArn: CERT });
  });

  it('treats empty web settings from unset CI secrets as not configured', () => {
    const config = parseConfig(contextOf({ alertEmail: 'ops@example.com', webDomain: '', webCertificateArn: '' }));

    expect(config.web).toBeUndefined();
  });

  it.each([
    ['only a domain', { webDomain: 'portal.example.net' }, /set together/],
    ['only a certificate', { webCertificateArn: CERT }, /set together/],
    ['a bare domain', { webDomain: 'example', webCertificateArn: CERT }, /webDomain/],
    ['a URL', { webDomain: 'https://portal.example.net', webCertificateArn: CERT }, /webDomain/],
    ['a wildcard', { webDomain: '*.example.net', webCertificateArn: CERT }, /webDomain/],
    ['a port', { webDomain: 'portal.example.net:443', webCertificateArn: CERT }, /webDomain/],
    ['a path', { webDomain: 'portal.example.net/app', webCertificateArn: CERT }, /webDomain/],
    ['a certificate outside us-east-1', { webDomain: 'portal.example.net', webCertificateArn: CERT.replace('us-east-1', 'ap-southeast-1') }, /us-east-1/],
    ['not a certificate', { webDomain: 'portal.example.net', webCertificateArn: 'arn:aws:s3:::bucket' }, /us-east-1/],
  ])('rejects %s', (_name, web, error) => {
    expect(() => parseConfig(contextOf({ alertEmail: 'ops@example.com', ...web }))).toThrow(error);
  });

  it('adds the audit trail only when asked for', () => {
    expect(parseConfig(contextOf({ alertEmail: 'ops@example.com', audit: 'true' })).audit).toBe(true);
    expect(parseConfig(contextOf({ alertEmail: 'ops@example.com', audit: true })).audit).toBe(true);
    expect(parseConfig(contextOf({ alertEmail: 'ops@example.com', audit: '1' })).audit).toBe(false);
  });

  it('adds the CDK guard only when asked for', () => {
    expect(parseConfig(contextOf({ alertEmail: 'ops@example.com', cdkGuard: 'true' })).cdkGuard).toBe(true);
    expect(parseConfig(contextOf({ alertEmail: 'ops@example.com', cdkGuard: 'yes' })).cdkGuard).toBe(false);
  });
});
