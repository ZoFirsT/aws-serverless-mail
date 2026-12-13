import { App, Stack } from 'aws-cdk-lib';
import { Template } from 'aws-cdk-lib/assertions';
import { describe, expect, it } from 'vitest';
import { buildApp, STACK_IDS } from '../lib/app';
import { parseConfig } from '../lib/config';

function build(): App {
  const app = new App();
  const config = parseConfig((key) => ({ alertEmail: 'ops@example.com' })[key]);
  buildApp(app, config, '123456789012');
  return app;
}

describe('buildApp', () => {
  it('creates the Phase 0 stacks in ap-southeast-1', () => {
    const app = build();

    const stacks = app.node.children.filter((c): c is Stack => c instanceof Stack);

    expect(stacks.map((s) => s.node.id).sort()).toEqual([STACK_IDS.foundation, STACK_IDS.githubOidc].sort());
    for (const stack of stacks) {
      expect(stack.region).toBe('ap-southeast-1');
      expect(stack.account).toBe('123456789012');
    }
  });

  it('tags taggable resources with the project name', () => {
    const app = build();

    const oidc = Template.fromStack(app.node.findChild(STACK_IDS.githubOidc) as Stack);

    oidc.hasResourceProperties('AWS::IAM::Role', {
      Tags: [{ Key: 'Project', Value: 'aws-serverless-mail' }],
    });
  });
});
