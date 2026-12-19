import { Duration, type Stack } from 'aws-cdk-lib';
import type * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as events from 'aws-cdk-lib/aws-events';
import * as targets from 'aws-cdk-lib/aws-events-targets';
import * as iam from 'aws-cdk-lib/aws-iam';
import type * as lambda from 'aws-cdk-lib/aws-lambda';
import type * as s3 from 'aws-cdk-lib/aws-s3';
import type * as sns from 'aws-cdk-lib/aws-sns';
import { alarmOnErrors, RARE_RUN_ALARM } from './alarms';
import { goFunction } from './go-code';
import {
  DRAFTS_PREFIX,
  DSN_PREFIX,
  ENVELOPE_PREFIX,
  JANITOR_FUNCTION_NAME,
  JANITOR_RULE_NAME,
  OUTBOUND_PREFIX,
  PARSED_PREFIX,
  RAW_MAIL_PREFIX,
} from './names';
import { grantScopedWrites, type ScopedWrite } from './table-grants';

/** Sunday 20:00 UTC, Monday 03:00 in Thailand: an hour after the trash purger. */
const WEEKLY = events.Schedule.cron({ weekDay: 'SUN', hour: '20', minute: '0' });
/** It stops starting new work 30 s before this, and the next run continues. */
const JANITOR_TIMEOUT = Duration.minutes(10);
/** It holds the keys of all stored mail at once. */
const JANITOR_MEMORY_MB = 512;

/** What raw mail is stored under. */
const RAW_PREFIXES = [RAW_MAIL_PREFIX, OUTBOUND_PREFIX, DSN_PREFIX, DRAFTS_PREFIX];
/** The only attributes it may read of any item: which raw mail a message names, and the counts. */
const READ_ATTRIBUTES = ['PK', 'SK', 'blobKey', 'refs'];
/** A count goes with its raw mail. */
const JANITOR_WRITES: readonly ScopedWrite[] = [{ keys: ['BLOB#*'], actions: ['dynamodb:DeleteItem'] }];

export interface JanitorProps {
  readonly table: dynamodb.ITable;
  readonly bucket: s3.IBucket;
  readonly alarmTopic: sns.ITopic;
}

/** The janitor (#114): once a week it deletes the stored mail that no mailbox uses any more. */
export function createJanitor(stack: Stack, { table, bucket, alarmTopic }: JanitorProps): lambda.Function {
  const fn = goFunction(stack, 'JanitorFunction', JANITOR_FUNCTION_NAME, 'janitor', {
    description: 'Deletes stored mail that no mailbox uses any more, once a week',
    memorySize: JANITOR_MEMORY_MB,
    timeout: JANITOR_TIMEOUT,
    environment: { TABLE_NAME: table.tableName, BUCKET_NAME: bucket.bucketName },
  });
  fn.addToRolePolicy(
    new iam.PolicyStatement({
      actions: ['dynamodb:Scan'],
      resources: [table.tableArn],
      conditions: {
        StringEquals: { 'dynamodb:Select': 'SPECIFIC_ATTRIBUTES' },
        'ForAllValues:StringEquals': { 'dynamodb:Attributes': READ_ATTRIBUTES },
        Null: { 'dynamodb:Attributes': 'false' },
      },
    }),
  );
  grantScopedWrites(fn, table, JANITOR_WRITES);
  fn.addToRolePolicy(
    new iam.PolicyStatement({ actions: ['s3:ListBucket'], resources: [bucket.bucketArn], conditions: { StringEquals: { 's3:prefix': RAW_PREFIXES } } }),
  );
  // Without DeleteObjectVersion: what it deletes stays as an old version for 30 days.
  fn.addToRolePolicy(
    new iam.PolicyStatement({
      actions: ['s3:DeleteObject'],
      resources: [...RAW_PREFIXES, PARSED_PREFIX, ENVELOPE_PREFIX].map((prefix) => bucket.arnForObjects(`${prefix}*`)),
    }),
  );
  new events.Rule(stack, 'JanitorSchedule', {
    ruleName: JANITOR_RULE_NAME,
    description: 'Runs the janitor',
    schedule: WEEKLY,
    // What a failed run left is deleted by the next one.
    targets: [new targets.LambdaFunction(fn, { retryAttempts: 0 })],
  });
  alarmOnErrors(stack, fn, JANITOR_FUNCTION_NAME, alarmTopic, 'mail that no mailbox uses stays in S3', RARE_RUN_ALARM);
  return fn;
}
