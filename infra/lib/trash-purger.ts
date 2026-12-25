import { Duration, type Stack } from 'aws-cdk-lib';
import type * as cognito from 'aws-cdk-lib/aws-cognito';
import type * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as events from 'aws-cdk-lib/aws-events';
import * as targets from 'aws-cdk-lib/aws-events-targets';
import * as iam from 'aws-cdk-lib/aws-iam';
import type * as lambda from 'aws-cdk-lib/aws-lambda';
import type * as sns from 'aws-cdk-lib/aws-sns';
import { alarmOnErrors, RARE_RUN_ALARM } from './alarms';
import { goFunction } from './go-code';
import { TRASH_PURGER_FUNCTION_NAME, TRASH_PURGER_RULE_NAME } from './names';
import { grantScopedWrites, grantTableReads, type ScopedWrite } from './table-grants';

/** 19:00 UTC, 02:00 in Thailand: few people change their mailbox then. */
const DAILY = events.Schedule.cron({ hour: '19', minute: '0' });
/** It stops starting new work 30 s before this, and the next run continues. */
const PURGER_TIMEOUT = Duration.minutes(5);
const PURGER_MEMORY_MB = 256;

/**
 * A permanent delete, as in the webmail: the message, its folder's counters,
 * the quota and a sync tombstone (USR#), and the raw message's reference count
 * (BLOB#). The raw message itself stays in S3, which this role cannot reach.
 * A deleted mailbox (#183) also leaves its thread index (MID#) and its entry in
 * the list of deleted mailboxes, and may leave its devices (PUSH#) and its
 * recovery address (RCV#).
 */
const PURGER_WRITES: readonly ScopedWrite[] = [
  { keys: ['USR#*'], actions: ['dynamodb:PutItem', 'dynamodb:UpdateItem', 'dynamodb:DeleteItem'] },
  { keys: ['BLOB#*'], actions: ['dynamodb:UpdateItem'] },
  { keys: ['MID#*', 'PUSH#*', 'RCV#*', 'DELETED'], actions: ['dynamodb:DeleteItem'] },
];

export interface TrashPurgerProps {
  readonly table: dynamodb.ITable;
  readonly userPool: cognito.IUserPool;
  readonly alarmTopic: sns.ITopic;
}

/**
 * The trash purger (#114): once a day it deletes the mail that has been in
 * Trash or Junk for 30 days, and erases what deleted mailboxes left (#183).
 */
export function createTrashPurger(stack: Stack, { table, userPool, alarmTopic }: TrashPurgerProps): lambda.Function {
  const fn = goFunction(stack, 'TrashPurgerFunction', TRASH_PURGER_FUNCTION_NAME, 'trash-purger', {
    description: 'Deletes mail that has been in Trash or Junk for 30 days, and the mail of deleted mailboxes, once a day',
    memorySize: PURGER_MEMORY_MB,
    timeout: PURGER_TIMEOUT,
    environment: { TABLE_NAME: table.tableName, USER_POOL_ID: userPool.userPoolId },
  });
  grantTableReads(fn, table);
  grantScopedWrites(fn, table, PURGER_WRITES);
  // The thread index of messages deleted before the mailbox: nothing lists it.
  fn.addToRolePolicy(
    new iam.PolicyStatement({
      actions: ['dynamodb:Scan'],
      resources: [table.tableArn],
      conditions: {
        StringEquals: { 'dynamodb:Select': 'SPECIFIC_ATTRIBUTES' },
        'ForAllValues:StringEquals': { 'dynamodb:Attributes': ['PK', 'SK'] },
        Null: { 'dynamodb:Attributes': 'false' },
      },
    }),
  );
  // The sign-in of a deleted mailbox, when the API could not delete it.
  fn.addToRolePolicy(new iam.PolicyStatement({ actions: ['cognito-idp:AdminDeleteUser'], resources: [userPool.userPoolArn] }));
  new events.Rule(stack, 'TrashPurgerSchedule', {
    ruleName: TRASH_PURGER_RULE_NAME,
    description: 'Runs the trash purger',
    schedule: DAILY,
    // What a failed run left is deleted by the next one.
    targets: [new targets.LambdaFunction(fn, { retryAttempts: 0 })],
  });
  const consequence = 'old mail stays in Trash and Junk, and the mail of deleted mailboxes is not erased';
  alarmOnErrors(stack, fn, TRASH_PURGER_FUNCTION_NAME, alarmTopic, consequence, RARE_RUN_ALARM);
  return fn;
}
