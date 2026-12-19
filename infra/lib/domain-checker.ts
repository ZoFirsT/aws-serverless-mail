import { Duration, type Stack } from 'aws-cdk-lib';
import type * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as events from 'aws-cdk-lib/aws-events';
import * as targets from 'aws-cdk-lib/aws-events-targets';
import * as iam from 'aws-cdk-lib/aws-iam';
import type * as lambda from 'aws-cdk-lib/aws-lambda';
import type * as sns from 'aws-cdk-lib/aws-sns';
import { alarmOnErrors, EVERY_5_MINUTES_ALARM } from './alarms';
import { goFunction } from './go-code';
import { DOMAIN_CHECKER_FUNCTION_NAME, DOMAIN_CHECKER_RULE_NAME, SES_IDENTITY_TAG } from './names';
import { grantScopedWrites, type ScopedWrite, TABLE_READS } from './table-grants';

/** How often the domains being set up are checked (architecture section 6). */
const CHECK_EVERY = Duration.minutes(5);
/**
 * A round makes a few DNS lookups (at most 5 s each) and an SES read per
 * domain being set up, one domain after another; it stops starting new ones
 * 20 s before this, and ends before the next round begins.
 */
const CHECKER_TIMEOUT = Duration.minutes(4);
const CHECKER_MEMORY_MB = 256;

/**
 * The checker moves a domain's status (DOM#), and records each move in the
 * append-only audit log (AUD#). It reads users and the audit log to know whom
 * to tell. It cannot write addresses, users or mail.
 */
const CHECKER_WRITES: readonly ScopedWrite[] = [
  { keys: ['DOM#*'], actions: ['dynamodb:UpdateItem'] },
  { keys: ['AUD#*'], actions: ['dynamodb:PutItem'] },
];

export interface DomainCheckerProps {
  readonly table: dynamodb.ITable;
  readonly alarmTopic: sns.ITopic;
  readonly noticeFrom?: string;
}

/**
 * The domain checker (#16): every five minutes it checks the domains being
 * set up and moves them to VERIFYING, ACTIVE or FAILED. A schedule and one
 * Lambda function, in place of a state machine per domain (ADR-015).
 */
export function createDomainChecker(stack: Stack, { table, alarmTopic, noticeFrom }: DomainCheckerProps): lambda.Function {
  const fn = goFunction(stack, 'DomainCheckerFunction', DOMAIN_CHECKER_FUNCTION_NAME, 'domain-checker', {
    description: 'Checks the DNS of domains being set up every 5 minutes, and activates them',
    memorySize: CHECKER_MEMORY_MB,
    timeout: CHECKER_TIMEOUT,
    environment: { TABLE_NAME: table.tableName, ...(noticeFrom ? { NOTICE_FROM: noticeFrom } : {}) },
  });
  fn.addToRolePolicy(new iam.PolicyStatement({ actions: TABLE_READS, resources: [table.tableArn] }));
  grantScopedWrites(fn, table, CHECKER_WRITES);
  const identities = stack.formatArn({ service: 'ses', resource: 'identity', resourceName: '*' });
  // Only the project's identities are read, never another workload's.
  fn.addToRolePolicy(
    new iam.PolicyStatement({
      actions: ['ses:GetEmailIdentity'],
      resources: [identities],
      conditions: { StringEquals: { [`aws:ResourceTag/${SES_IDENTITY_TAG.key}`]: SES_IDENTITY_TAG.value } },
    }),
  );
  // Notices go out only from the platform address; the identity resource
  // takes no tag condition (ADR-012), so the sender address is the limit.
  if (noticeFrom) {
    fn.addToRolePolicy(
      new iam.PolicyStatement({
        actions: ['ses:SendEmail'],
        resources: [identities],
        conditions: { StringEquals: { 'ses:FromAddress': noticeFrom } },
      }),
    );
  }
  new events.Rule(stack, 'DomainCheckerSchedule', {
    ruleName: DOMAIN_CHECKER_RULE_NAME,
    description: 'Runs the domain checker',
    schedule: events.Schedule.rate(CHECK_EVERY),
    // A round that failed is simply run again by the next one.
    targets: [new targets.LambdaFunction(fn, { retryAttempts: 0 })],
  });
  alarmOnErrors(stack, fn, DOMAIN_CHECKER_FUNCTION_NAME, alarmTopic, 'domains being set up are not checked', EVERY_5_MINUTES_ALARM);
  return fn;
}
