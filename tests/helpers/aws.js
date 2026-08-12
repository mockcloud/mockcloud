// tests/helpers/aws.js
// Returns AWS SDK clients pre-wired to hit the test MockCloud instance.
// Uses dummy credentials — MockCloud doesn't validate them by default
// (opt-in via MOCKCLOUD_VERIFY_SIGV4 / MOCKCLOUD_IAM, exercised in
// tests/sigv4.test.js and tests/iam-policy.test.js).

import { EC2Client } from '@aws-sdk/client-ec2';
import { IAMClient } from '@aws-sdk/client-iam';
import { S3Client } from '@aws-sdk/client-s3';
import { DynamoDBClient } from '@aws-sdk/client-dynamodb';
import { SQSClient } from '@aws-sdk/client-sqs';
import { SNSClient } from '@aws-sdk/client-sns';
import { LambdaClient } from '@aws-sdk/client-lambda';
import { CloudWatchClient } from '@aws-sdk/client-cloudwatch';
import { CloudWatchLogsClient } from '@aws-sdk/client-cloudwatch-logs';
import { ApiGatewayV2Client } from '@aws-sdk/client-apigatewayv2';

const DUMMY_CREDS = {
  credentials: { accessKeyId: 'test', secretAccessKey: 'test' },
  region: 'us-east-1',
};

export function makeClients(endpoint) {
  return {
    ec2:    new EC2Client({ ...DUMMY_CREDS, endpoint }),
    iam:    new IAMClient({ ...DUMMY_CREDS, endpoint }),
    s3:     new S3Client({ ...DUMMY_CREDS, endpoint, forcePathStyle: true }),
    dynamo: new DynamoDBClient({ ...DUMMY_CREDS, endpoint }),
    sqs:    new SQSClient({ ...DUMMY_CREDS, endpoint }),
    sns:    new SNSClient({ ...DUMMY_CREDS, endpoint }),
    lambda: new LambdaClient({ ...DUMMY_CREDS, endpoint }),
    cw:     new CloudWatchClient({ ...DUMMY_CREDS, endpoint }),
    logs:   new CloudWatchLogsClient({ ...DUMMY_CREDS, endpoint }),
    apigatewayv2: new ApiGatewayV2Client({ ...DUMMY_CREDS, endpoint }),
  };
}
