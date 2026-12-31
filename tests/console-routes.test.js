// tests/console-routes.test.js — the /mockcloud/{sqs,sns,eventbridge,cloudwatch}
// endpoints behind the console's pages. Regression: the Go cutover shipped the
// pages without these routes, so every call fell through to S3's 404.
import { describe, it, beforeAll, afterAll, beforeEach } from 'vitest';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  CreateQueueCommand, DeleteMessageCommand, GetQueueUrlCommand, ReceiveMessageCommand, SendMessageCommand, SetQueueAttributesCommand,
} from '@aws-sdk/client-sqs';
import { CreateTopicCommand, SetTopicAttributesCommand, SubscribeCommand } from '@aws-sdk/client-sns';
import { CreateBucketCommand, PutObjectCommand } from '@aws-sdk/client-s3';
import { startServer } from './helpers/server.js';
import { makeClients } from './helpers/aws.js';
import { awsJson } from './helpers/http.js';

let server, sqs, sns, s3;
beforeAll(async () => { server = await startServer(); ({ sqs, sns, s3 } = makeClients(server.endpoint)); });
afterAll(() => server.close());
beforeEach(() => server.resetStore());

async function call(method, path, body) {
  const r = await fetch(server.endpoint + '/mockcloud' + path, {
    method,
    headers: body ? { 'Content-Type': 'application/json' } : {},
    body: body ? JSON.stringify(body) : undefined,
  });
  return { status: r.status, body: await r.json() };
}
const eb = (op, payload) => awsJson(server.endpoint, `AmazonEventBridge.${op}`, payload);

describe('every list the console loads', () => {
  it('has a route', async () => {
    // Read from the console's own client, so a new page cannot ship without one.
    const src = readFileSync(new URL('../ui/src/api.js', import.meta.url), 'utf8');
    const paths = [...src.matchAll(/=> get\('([^']+)'\)/g)].map(m => m[1]);
    assert.ok(paths.length >= 14, `found only ${paths.length} paths in api.js`);
    for (const p of paths) assert.equal((await call('GET', p)).status, 200, p);
  });
});

describe('/mockcloud/sqs', () => {
  const createQueue = name => call('POST', '/sqs/queues', { name });

  it('creates, lists and deletes a queue', async () => {
    const made = await createQueue('orders');
    assert.equal(made.status, 201);
    assert.equal(made.body.type, 'standard');
    assert.equal((await createQueue('events.fifo')).body.type, 'fifo');
    assert.equal((await createQueue('orders')).status, 409);

    const { queues } = (await call('GET', '/sqs/queues')).body;
    assert.deepEqual(queues.map(q => q.name), ['events.fifo', 'orders']);

    assert.equal((await call('DELETE', '/sqs/queues/orders')).status, 200);
    assert.equal((await call('DELETE', '/sqs/queues/orders')).status, 404);
  });

  it('rejects names AWS would reject', async () => {
    for (const name of ['', 'a/b', 'a b', 'x'.repeat(81), '.fifo']) {
      assert.equal((await createQueue(name)).status, 400, JSON.stringify(name));
    }
  });

  it('sees queues made through the AWS API', async () => {
    const { QueueUrl } = await sqs.send(new CreateQueueCommand({ QueueName: 'sdk-q' }));
    await sqs.send(new SendMessageCommand({ QueueUrl, MessageBody: 'hi' }));
    const { queues } = (await call('GET', '/sqs/queues')).body;
    assert.equal(queues[0].messagesAvailable, 1);
    assert.equal(queues[0].url, QueueUrl);
  });

  it('sends, peeks, receives, deletes and purges', async () => {
    await createQueue('q');
    const at = '/sqs/queues/q';
    for (const body of ['one', 'two', 'three']) {
      assert.ok((await call('POST', `${at}/send`, { body })).body.messageId);
    }
    const peek = (await call('GET', `${at}/messages?limit=2`)).body;
    assert.equal(peek.total, 3);
    assert.deepEqual(peek.messages.map(m => m.body), ['one', 'two']);
    assert.ok(peek.messages.every(m => m.visible), 'peeking must not hide messages');

    const got = (await call('POST', `${at}/receive`, { max: 1 })).body.messages;
    assert.equal(got[0].body, 'one');
    const q = (await call('GET', '/sqs/queues')).body.queues[0];
    assert.deepEqual([q.messagesAvailable, q.messagesInFlight], [2, 1]);

    const del = await call('POST', `${at}/delete-message`, { receiptHandle: got[0].receiptHandle });
    assert.equal(del.body.removed, 1);
    assert.equal((await call('POST', `${at}/purge`, {})).body.purged, 2);
    assert.deepEqual((await call('GET', `${at}/messages`)).body.messages, []);
  });

  it('remembers what went through a queue, for the console only', async () => {
    await createQueue('fast-dead');
    await createQueue('fast');
    const { QueueUrl } = await sqs.send(new GetQueueUrlCommand({ QueueName: 'fast' }));
    await sqs.send(new SetQueueAttributesCommand({ QueueUrl, Attributes: {
      RedrivePolicy: JSON.stringify({ deadLetterTargetArn: 'arn:aws:sqs:us-east-1:000000000000:fast-dead', maxReceiveCount: 1 }),
    } }));
    const receive = () => sqs.send(new ReceiveMessageCommand({ QueueUrl }));
    const history = async () => (await call('GET', '/sqs/queues/fast/messages')).body;

    await sqs.send(new SendMessageCommand({ QueueUrl, MessageBody: 'done' }));
    const { Messages } = await receive();
    await sqs.send(new DeleteMessageCommand({ QueueUrl, ReceiptHandle: Messages[0].ReceiptHandle }));
    let seen = await history();
    assert.equal(seen.total, 0, 'a deleted message is really gone from the queue');
    assert.deepEqual([seen.processed, seen.finished.length], [1, 1]);
    const [m] = seen.finished;
    assert.deepEqual([m.body, m.outcome, m.receives], ['done', 'deleted', 1]);
    assert.ok(m.sent <= m.received && m.received <= m.finished);

    await sqs.send(new SendMessageCommand({ QueueUrl, MessageBody: 'poison' }));
    await receive();
    await receive(); // the redrive happens on the next receive
    await sqs.send(new SendMessageCommand({ QueueUrl, MessageBody: 'x'.repeat(5000) }));
    assert.equal((await call('POST', '/sqs/queues/fast/purge', {})).body.purged, 1);
    seen = await history();
    assert.deepEqual(seen.finished.map(f => f.outcome), ['purged', 'dead-lettered', 'deleted'], 'newest first');
    assert.ok(seen.finished[0].body.length < 2100, 'long bodies are cut');
    assert.equal(seen.processed, 1, 'only deleted messages count as processed');
    assert.equal((await call('GET', '/sqs/queues')).body.queues.find(q => q.name === 'fast').processed, 1);
  });

  it('receives FIFO messages one group at a time', async () => {
    await createQueue('f.fifo');
    for (const body of ['1', '2']) await call('POST', '/sqs/queues/f.fifo/send', { body });
    const got = (await call('POST', '/sqs/queues/f.fifo/receive', { max: 10 })).body.messages;
    assert.deepEqual(got.map(m => m.body), ['1']);
  });

  it('moves messages to the dead-letter queue like the AWS API', async () => {
    const { QueueUrl } = await sqs.send(new CreateQueueCommand({ QueueName: 'src' }));
    await createQueue('dlq');
    await sqs.send(new SetQueueAttributesCommand({ QueueUrl, Attributes: {
      RedrivePolicy: JSON.stringify({ deadLetterTargetArn: 'arn:aws:sqs:us-east-1:000000000000:dlq', maxReceiveCount: 1 }),
    } }));
    await call('POST', '/sqs/queues/src/send', { body: 'bad' });
    await call('POST', '/sqs/queues/src/receive', {});
    assert.deepEqual((await call('POST', '/sqs/queues/src/receive', {})).body.messages, []);
    assert.equal((await call('GET', '/sqs/queues/dlq/messages')).body.total, 1);
    assert.deepEqual((await call('GET', '/sqs/queues/src/messages')).body.messages, []);
  });

  it('answers 404 for a missing queue on every action', async () => {
    assert.equal((await call('GET', '/sqs/queues/no/messages')).status, 404);
    for (const a of ['send', 'receive', 'purge']) {
      assert.equal((await call('POST', `/sqs/queues/no/${a}`, {})).status, 404, a);
    }
  });
});

describe('/mockcloud/sns', () => {
  it('creates, lists and deletes a topic', async () => {
    const made = await call('POST', '/sns/topics', { name: 'alerts' });
    assert.equal(made.status, 201);
    assert.equal((await call('POST', '/sns/topics', { name: 'alerts' })).status, 409);
    assert.equal((await call('POST', '/sns/topics', { name: 'a b' })).status, 400);
    assert.deepEqual((await call('GET', '/sns/topics')).body.topics[0].subscriptions, []);
    const path = `/sns/topics/${encodeURIComponent(made.body.arn)}`;
    assert.equal((await call('DELETE', path)).status, 200);
    assert.equal((await call('DELETE', path)).status, 404);
  });

  it('makes topics the AWS API can change', async () => {
    const { arn } = (await call('POST', '/sns/topics', { name: 't' })).body;
    await sns.send(new SetTopicAttributesCommand({ TopicArn: arn, AttributeName: 'DisplayName', AttributeValue: 'T' }));
  });

  it('publishes to the subscribers', async () => {
    const { TopicArn } = await sns.send(new CreateTopicCommand({ Name: 't' }));
    await call('POST', '/sqs/queues', { name: 'sub' });
    await sns.send(new SubscribeCommand({ TopicArn, Protocol: 'sqs', Endpoint: 'arn:aws:sqs:us-east-1:000000000000:sub' }));
    assert.ok((await call('POST', '/sns/topics/t/publish', { message: 'hello' })).body.messageId);
    assert.equal((await call('POST', '/sns/topics/none/publish', { message: 'x' })).status, 404);

    let messages = [];
    for (let i = 0; i < 50 && !messages.length; i++) {
      ({ messages } = (await call('GET', '/sqs/queues/sub/messages')).body);
      if (!messages.length) await new Promise(r => setTimeout(r, 50));
    }
    assert.equal(JSON.parse(messages[0].body).Message, 'hello');
    const [topic] = (await call('GET', '/sns/topics')).body.topics;
    assert.deepEqual([topic.published, topic.subscriptions.length], [1, 1]);
  });
});

describe('/mockcloud/eventbridge', () => {
  it('lists buses, rules and events, and deletes a rule', async () => {
    await eb('CreateEventBus', { Name: 'app' });
    await eb('PutRule', { Name: 'nightly', ScheduleExpression: 'rate(1 day)' });
    await eb('PutTargets', { Rule: 'nightly', Targets: [{ Id: '1', Arn: 'arn:aws:sqs:us-east-1:000000000000:q' }] });
    await eb('PutEvents', { Entries: [1, 2].map(n => ({ Source: `s${n}`, DetailType: 'T', Detail: '{}' })) });

    assert.deepEqual((await call('GET', '/eventbridge/buses')).body.buses,
      [{ name: 'app', ruleCount: 0 }, { name: 'default', ruleCount: 1 }]);
    const [rule] = (await call('GET', '/eventbridge/buses/default/rules')).body.rules;
    assert.deepEqual([rule.name, rule.state, rule.scheduleExpression, rule.targetCount],
      ['nightly', 'ENABLED', 'rate(1 day)', 1]);
    assert.deepEqual((await call('GET', '/eventbridge/events')).body.events.map(e => e.source), ['s2', 's1']);
    assert.equal((await call('GET', '/eventbridge/events?limit=1')).body.events.length, 1);

    assert.equal((await call('DELETE', '/eventbridge/buses/default/rules/nightly')).status, 200);
    assert.equal((await call('DELETE', '/eventbridge/buses/default/rules/nightly')).status, 404);
    assert.equal((await call('GET', '/eventbridge/buses/none/rules')).status, 404);
  });
});

describe('/mockcloud/cloudwatch/dashboard', () => {
  it('counts what is really there', async () => {
    await s3.send(new CreateBucketCommand({ Bucket: 'dash-bucket' }));
    await s3.send(new PutObjectCommand({ Bucket: 'dash-bucket', Key: 'a', Body: 'x' }));
    await call('POST', '/sqs/queues', { name: 'q' });
    await call('POST', '/sqs/queues/q/send', { body: 'm' });
    await call('POST', '/sns/topics', { name: 't' });
    await eb('PutRule', { Name: 'r', ScheduleExpression: 'rate(1 day)' });

    const { status, body } = await call('GET', '/cloudwatch/dashboard');
    assert.equal(status, 200);
    assert.deepEqual(body.live, {
      lambdaFunctions: 0, lambdaInvocations: 0, lambdaErrors: 0, s3Buckets: 1, s3Objects: 1,
      sqsQueues: 1, sqsMessages: 1, dynamoTables: 0, ec2Running: 0, snsTopics: 1, ebRules: 1,
    });
    for (const k of ['lambdaInvocations', 'lambdaErrors', 's3Objects', 's3Bytes', 'sqsMessages', 'dynamoLatency', 'ec2Running']) {
      assert.ok(Array.isArray(body[k]), k);
    }
  });

  it('charts the latest 24 samples', async () => {
    await awsJson(server.endpoint, 'GraniteServiceVersion20100801.PutMetricData', {
      Namespace: 'MockCloud/EC2',
      MetricData: Array.from({ length: 30 }, (_, i) => ({ MetricName: 'RunningInstances', Value: i })),
    });
    const { ec2Running } = (await call('GET', '/cloudwatch/dashboard')).body;
    assert.equal(ec2Running.length, 24);
    assert.equal(ec2Running.at(-1).v, 29);
  });
});
