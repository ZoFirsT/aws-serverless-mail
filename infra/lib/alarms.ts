import { Duration } from 'aws-cdk-lib';
import * as cloudwatch from 'aws-cdk-lib/aws-cloudwatch';
import * as cloudwatchActions from 'aws-cdk-lib/aws-cloudwatch-actions';
import type * as lambda from 'aws-cdk-lib/aws-lambda';
import type * as sns from 'aws-cdk-lib/aws-sns';
import type { Construct } from 'constructs';

const PERIOD = Duration.minutes(5);
/**
 * Errors are crashes and timeouts: a handled failure answers 5xx or reports
 * a batch item instead. One may be a cold start's bad luck; three in five
 * minutes is a fault (#25).
 */
const ERRORS_THRESHOLD = 3;

/** How many errors, within what time, raise the alarm. */
export interface ErrorsLimit {
  readonly threshold: number;
  readonly period?: Duration;
}

/** For a function that runs every 5 minutes: it can never fail 3 times in as many. */
export const EVERY_5_MINUTES_ALARM: ErrorsLimit = { threshold: 2, period: Duration.minutes(15) };
/** For a function that runs once a day or less. */
export const RARE_RUN_ALARM: ErrorsLimit = { threshold: 1 };

/**
 * Alarms, to the alarm topic, when the function crashes or times out again and
 * again. A function that runs on a schedule passes a limit it can reach.
 */
export function alarmOnErrors(
  scope: Construct,
  fn: lambda.IFunction,
  functionName: string,
  topic: sns.ITopic,
  what: string,
  { threshold, period = PERIOD }: ErrorsLimit = { threshold: ERRORS_THRESHOLD },
): void {
  const alarm = fn.metricErrors({ period, statistic: 'Sum' }).createAlarm(scope, `${fn.node.id}ErrorsAlarm`, {
    alarmName: `${functionName}-errors`,
    alarmDescription: `${functionName} ${threshold === 1 ? 'failed' : `crashed or timed out ${threshold} times in ${period.toMinutes()} minutes`}: ${what}. Check its logs.`,
    threshold,
    evaluationPeriods: 1,
    comparisonOperator: cloudwatch.ComparisonOperator.GREATER_THAN_OR_EQUAL_TO_THRESHOLD,
    treatMissingData: cloudwatch.TreatMissingData.NOT_BREACHING,
  });
  alarm.addAlarmAction(new cloudwatchActions.SnsAction(topic));
}
