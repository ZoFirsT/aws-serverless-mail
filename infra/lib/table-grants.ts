import type * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as iam from 'aws-cdk-lib/aws-iam';
import type * as lambda from 'aws-cdk-lib/aws-lambda';

/** The reads every function of the single table needs. */
export const TABLE_READS = ['dynamodb:GetItem', 'dynamodb:BatchGetItem', 'dynamodb:Query'];

/** A DynamoDB write limited by partition key (`dynamodb:LeadingKeys`). */
export interface ScopedWrite {
  readonly keys: readonly string[];
  readonly actions: readonly string[];
  /** The only attributes to write, the keys included; without it, any. */
  readonly attributes?: readonly string[];
}

export function grantTableReads(fn: lambda.Function, table: dynamodb.ITable): void {
  fn.addToRolePolicy(new iam.PolicyStatement({ actions: TABLE_READS, resources: [table.tableArn] }));
}

/** Grants each write only on items whose partition key matches its patterns, and only the attributes it names. */
export function grantScopedWrites(fn: lambda.Function, table: dynamodb.ITable, writes: readonly ScopedWrite[]): void {
  for (const { keys, actions, attributes } of writes) {
    fn.addToRolePolicy(
      new iam.PolicyStatement({
        actions: [...actions],
        resources: [table.tableArn],
        conditions: {
          'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': [...keys] },
          ...(attributes && { 'ForAllValues:StringEquals': { 'dynamodb:Attributes': [...attributes] } }),
          Null: { 'dynamodb:LeadingKeys': 'false', ...(attributes && { 'dynamodb:Attributes': 'false' }) },
        },
      }),
    );
  }
}
