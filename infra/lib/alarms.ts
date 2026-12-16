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

/** Alarms, to the alarm topic, when the function crashes or times out again and again. */
export function alarmOnErrors(scope: Construct, fn: lambda.IFunction, functionName: string, topic: sns.ITopic, what: string): void {
  const alarm = fn.metricErrors({ period: PERIOD, statistic: 'Sum' }).createAlarm(scope, `${fn.node.id}ErrorsAlarm`, {
    alarmName: `${functionName}-errors`,
    alarmDescription: `${functionName} crashed or timed out ${ERRORS_THRESHOLD} times in 5 minutes: ${what}. Check its logs.`,
    threshold: ERRORS_THRESHOLD,
    evaluationPeriods: 1,
    comparisonOperator: cloudwatch.ComparisonOperator.GREATER_THAN_OR_EQUAL_TO_THRESHOLD,
    treatMissingData: cloudwatch.TreatMissingData.NOT_BREACHING,
  });
  alarm.addAlarmAction(new cloudwatchActions.SnsAction(topic));
}
