# ☁ MockCloud

**Free, open-source local AWS emulator. No account. No token. No credit card. MIT licensed.**

Run AWS services on your machine. Point your SDK at `localhost:4566` and go.

```bash
npx mockcloud          # coming soon
# or build from source (Go ≥1.22 + Node for the console & Lambda):
git clone https://github.com/mockcloud/mockcloud
cd mockcloud
npm --prefix ui install && npm run build   # build console + embed it in the binary
./bin/mockcloud
```

```
AWS API  →  http://127.0.0.1:4566
Console  →  http://127.0.0.1:4567
```

---

## Why MockCloud exists

[LocalStack](https://localstack.cloud) used to be the easy answer for "run AWS locally."
Then the features most teams actually reach for — S3 notifications, DynamoDB streams,
Lambda triggers, the cross-service wiring that makes integration tests worth writing —
drifted behind the paid **Pro** tier. The free Community edition kept shrinking.

MockCloud is the unapologetically free alternative: **17 of the most-used AWS services**,
the cross-service plumbing that actually fires, and a visual console — all under the MIT
license. No account, no auth token, no usage limits, no telemetry, no "upgrade to unlock."

It's a single **Go binary** with the console embedded and **zero third-party
dependencies** (the AWS SDKs are dev-only, for the test suite). One static file
to drop on any machine. Clone it, read it, hack on it.

- **No AWS account needed** — develop and test completely offline
- **Single static binary** — the console is embedded; no runtime to install (Node is optional, only for Lambda — see below)
- **Visual console included** — browser UI to inspect every service
- **Cross-service wiring is real** — S3 → SQS/SNS/Lambda, SNS → SQS/Lambda, SQS → Lambda, EventBridge → SQS/SNS/Lambda/Step Functions, DynamoDB Streams → Lambda, and SES inbound → S3/SNS/Lambda all actually fire
- **SDK-tested** — the same suite of real `@aws-sdk/*` clients that guided the Node→Go rewrite gates every commit (presigned URLs even exercise live SigV4); see [docs/MIGRATION.md](docs/MIGRATION.md)
- **Lambda runs real Node.js** — the Go server shells out to `node` (on `PATH` or `MOCKCLOUD_NODE_BIN`) to execute function code

---

## Supported services

17 services, focused on depth over breadth.

| Service | Status | What works |
|---|:---:|---|
| **S3** | ✅ | Buckets & objects (disk-persisted, real ETags), **multipart upload**, **CopyObject**, **Range GET / conditional requests**, **DeleteObjects**, **virtual-host addressing**, **presigned URLs** (GET/PUT + expiry), **versioning** (version IDs, delete markers, `ListObjectVersions`), **bucket notifications** → SQS/SNS/Lambda, **CORS** (preflight + enforcement), website, ACL, tagging, policy, public-access-block |
| **DynamoDB** | ✅ | Tables, items, Query/Scan, **GSI & LSI** (KEYS_ONLY/INCLUDE/ALL projections), condition / update / filter / projection **expressions**, BatchWrite/Get, **TransactWriteItems / TransactGetItems** (atomic, ordered cancellation reasons) |
| **DynamoDB Streams** | ✅ | INSERT / MODIFY / REMOVE records, Lambda triggers via event-source mappings |
| **Lambda** | ✅ | Create / invoke / delete, zip upload, **real Node.js sandbox execution**, environment variables, timeout enforcement, layers, Get/Update function configuration, **SQS event-source mappings** (auto-poll + DLQ redrive), logs → CloudWatch Logs |
| **API Gateway v2** | 🟡 | HTTP APIs — Create/Get/Delete Api/Integration/Route/Stage, **real request routing** (`$default` + exact `METHOD /path` route keys) that synchronously invokes a Lambda via **AWS_PROXY** (payload format 2.0) and proxies its response back, at `/_aws/execute-api/{apiId}/{stage}/...` |
| **SQS** | ✅ | Standard **and FIFO** queues (message groups, content/id dedup, sequence numbers, ordered delivery), send/receive/delete/purge, **batch send/delete**, **ChangeMessageVisibility**, **long polling** (`WaitTimeSeconds`), **`DelaySeconds`**, **message attributes** + MD5, **DLQ / `RedrivePolicy`** + `ApproximateReceiveCount` |
| **SNS** | ✅ | Topics, subscriptions, fan-out to SQS + Lambda, **`FilterPolicy`** (exact / `anything-but` / prefix / numeric / exists; attribute or body scope), **message attributes**, **`RawMessageDelivery`**, **`PublishBatch`**, subscription / topic attributes |
| **EventBridge** | ✅ | Rules, targets, real fan-out to Lambda / SQS / SNS / **Step Functions**, **scheduled rules** (`rate(...)`, cron approximated) |
| **Step Functions** | ✅ | State machines, executions (async completion + history), Describe/List, **EventBridge → StartExecution** target |
| **Bedrock** | ✅ | `InvokeModel` / `Converse` (+ **streaming** via `vnd.amazon.eventstream`), **configurable canned responses + fault injection** via the `/mockcloud/bedrock` control plane, guardrail stub |
| **SES** | ✅ | SendEmail / SendRawEmail, identities, send quota/stats, **inbound receipt rules** → S3 / SNS / Lambda (control-plane driven) |
| **IAM** | ✅ | Users, roles, policies, access keys |
| **STS** | ✅ | AssumeRole, GetCallerIdentity, GetSessionToken |
| **Secrets Manager** | ✅ | Create / get / update / delete secrets |
| **CloudWatch** | ✅ | PutMetricData, GetMetricStatistics, ListMetrics, live activity metrics (ring-buffer storage) |
| **CloudWatch Logs** | ✅ | Log groups / streams, PutLogEvents, FilterLogEvents, Lambda execution logs → `/aws/lambda/<fn>` |
| **EC2** | 🟡 | Simulated instances (run/stop/start/terminate), security groups, key pairs, VPC/subnet/AZ describes |

✅ broad coverage · 🟡 core operations

### Known limitations

MockCloud favors realistic behavior for everyday SDK/Terraform workflows over
100% API fidelity. Notable gaps:

- **Signatures and IAM are not enforced by default** — any well-formed request
  is accepted. Opt in with `MOCKCLOUD_VERIFY_SIGV4=true` (recompute SigV4) and
  `MOCKCLOUD_IAM=soft|strict` (evaluate policies). The SigV4 reconstruction
  targets the canonical forms the AWS SDK v3 clients produce; exotic S3 key
  double-encoding isn't covered.
- **EventBridge `cron(...)`** schedules are approximated to a ~1-minute cadence;
  `rate(...)` is exact. Event-pattern matching covers `source` + `detail-type`.
- **SNS `FilterPolicy`** and **CloudWatch Logs filter patterns** implement a
  common subset, not the full grammar.
- **Bedrock** responses are canned/configurable, not real model output;
  streaming emits well-formed event-stream frames for a representative event set.
- **SES inbound** can't receive real SMTP — receipt rules are driven via the
  `/mockcloud/ses/inbound` control-plane endpoint.
- **MD5 of message attributes** follows the AWS canonical encoding for String /
  Binary types.

---

## Quick start

### npm (recommended)

```bash
npm install -g mockcloud   # coming soon
mockcloud
```

### Docker

```bash
docker pull ghcr.io/mockcloud/mockcloud:latest
docker run -p 4566:4566 -p 4567:4567 ghcr.io/mockcloud/mockcloud
```

### From source

```bash
git clone https://github.com/mockcloud/mockcloud
cd mockcloud
npm install
npm --prefix ui install   # console UI dependencies
npm run ui:build          # build the console UI
npm start                 # start on :4566 (API) + :4567 (console)
```

---

## Connect your SDK

### AWS CLI

```bash
export AWS_ENDPOINT_URL=http://127.0.0.1:4566
export AWS_ACCESS_KEY_ID=local
export AWS_SECRET_ACCESS_KEY=local
export AWS_DEFAULT_REGION=us-east-1

aws s3 mb s3://my-bucket
aws s3 cp ./file.txt s3://my-bucket/
aws dynamodb list-tables
aws sqs create-queue --queue-name my-queue
```

### AWS SDK (Node.js)

```js
import { S3Client, ListBucketsCommand } from "@aws-sdk/client-s3";

const s3 = new S3Client({
  endpoint: "http://127.0.0.1:4566",
  region: "us-east-1",
  credentials: { accessKeyId: "local", secretAccessKey: "local" },
  forcePathStyle: true,   // required for S3
});

await s3.send(new ListBucketsCommand({}));
```

### Terraform

```hcl
provider "aws" {
  access_key                  = "local"
  secret_key                  = "local"
  region                      = "us-east-1"
  skip_credentials_validation = true
  skip_metadata_api_check     = true
  skip_requesting_account_id  = true

  endpoints {
    s3       = "http://127.0.0.1:4566"
    dynamodb = "http://127.0.0.1:4566"
    lambda   = "http://127.0.0.1:4566"
    sqs      = "http://127.0.0.1:4566"
    sns      = "http://127.0.0.1:4566"
    iam      = "http://127.0.0.1:4566"
  }
}
```

---

## Environment variables

| Variable | Default | Description |
|---|---|---|
| `PORT` | `4566` | AWS API port |
| `UI_PORT` | `4567` | Console UI port |
| `HOST` | `127.0.0.1` | Bind address (`0.0.0.0` for Docker) |
| `MOCKCLOUD_ALLOWED_ORIGINS` | (empty) | Comma-separated extra `Origin` values added to the CORS allowlist (the default allows only `http://localhost` / `http://127.0.0.1` on the API and UI ports). Required for browser console access from any other origin — mutating cross-origin requests are otherwise rejected with 403 |
| `MOCKCLOUD_S3_ROOT` | `~/.mockcloud/s3` | Where S3 object bytes are persisted |
| `MOCKCLOUD_DYNAMODB_ROOT` | `~/.mockcloud/dynamodb` | Where DynamoDB tables are persisted |
| `MOCKCLOUD_DYNAMODB_PERSIST` | `on` | Set to `off` (exact string) to keep DynamoDB tables in memory only — disables the debounced disk snapshot and the shutdown flush |
| `MOCKCLOUD_PUBLIC_URL` | `http://localhost:4566` | The address clients use to reach the API. It is part of every SQS queue URL, so set it when MockCloud runs in a container network, for example `http://mockcloud.my-namespace.svc:4566` |
| `MOCKCLOUD_DISABLE_UI` | `false` | Skip the console UI server (headless / CI — only the API listens) |
| `MOCKCLOUD_ENABLE_TERMINAL` | `false` | Enable the in-console shell. It runs host commands, so it's off by default; loopback binds only unless set to `force` |
| `MOCKCLOUD_MAX_INTERNAL_INVOKES` | `200` | Re-entrancy cap: max internally-triggered (S3/SNS/EventBridge/Streams) Lambda invokes per 5s |
| `MOCKCLOUD_MAX_LOG_STREAMS` | `200` | Max log streams kept per CloudWatch Logs group — Lambda creates one stream per invocation, and the oldest auto-created streams are evicted past the cap (streams created via the `CreateLogStream` API are never auto-evicted) |
| `MOCKCLOUD_VERIFY_SIGV4` | `false` | When `true`, recompute the SigV4 signature (Authorization header or presigned query) against the stored secret and reject mismatches — `403 SignatureDoesNotMatch` / `InvalidAccessKeyId`. Off by default (any well-formed request is accepted) |
| `MOCKCLOUD_IAM` | `off` | `soft` logs would-be authorization denials; `strict` enforces identity + resource policies for S3/SQS/SNS/Lambda/STS and returns `403 AccessDenied`. Off by default |
| `MOCKCLOUD_POLL_INTERVAL_MS` | `1000` | Background poll cadence (SQS→Lambda mappings, EventBridge schedules) |

---

## Console UI

Open `http://127.0.0.1:4567` in your browser for a visual dashboard of every service —
create/delete resources, inspect state, invoke Lambdas, peek SQS queues, browse DynamoDB
items, and watch live metrics.

---

## Storage

S3 object bytes and DynamoDB tables persist to disk (under `~/.mockcloud/`) and survive
restarts; object versions live in a `.mockcloud-versions` sidecar alongside each bucket.
Everything else is in-memory and resets on restart.

---

## Testing

The test suite is **SDK-driven**: it boots the AWS dispatch layer on an ephemeral port and
drives it with the real `@aws-sdk/*` clients (S3, DynamoDB, SQS, SNS, Lambda, EC2, CloudWatch,
CloudWatch Logs) plus the S3 request presigner — so the tests exercise the exact wire format
AWS SDKs send. Services whose SDK clients aren't dev-deps (EventBridge, Step Functions, SES,
Bedrock) are driven at the wire level via small `tests/helpers/http.js` helpers that
reproduce the same request shapes.

```bash
npm test          # vitest run
npm run test:watch
```

CI runs the full suite on every pull request (Node 18 & 20).

---

## Architecture

MockCloud is a single Node process that runs two HTTP listeners. The `:4566` listener handles every AWS API call: it first tries the internal `/mockcloud/*` router (used by the console UI and tooling), then falls through to an AWS dispatcher that routes each call to one of 16 service handlers by `X-Amz-Target` header, `Action` parameter, or URL path. The `:4567` listener is a static file server for the prebuilt React console. All service state lives in a single in-memory `store`; S3 object bytes are additionally written to disk under `~/.mockcloud/s3/`.

```mermaid
flowchart LR
    sdk["AWS SDK clients<br/>(any language)"]
    browser["Console UI<br/>(browser)"]

    subgraph daemon["mockcloud daemon — single Node process"]
        direction TB
        ui4567["Static UI server<br/>:4567"]
        aws4566["AWS API listener<br/>:4566"]

        internal["/mockcloud/* router<br/>health · status · trail<br/>reset · export · import"]
        dispatcher["AWS dispatcher<br/>routes by target / action / path"]

        subgraph services["service handlers (16)"]
            direction LR
            sns["SNS"]
            eb["EventBridge"]
            ddbs["DynamoDB Streams"]
            lambda["Lambda"]
            sqs["SQS"]
            s3svc["S3"]
            ec2svc["EC2"]
            apigw["API Gateway v2"]
            others["8 other handlers<br/>dynamodb · iam (incl. STS)<br/>secretsmanager · ses<br/>stepfunctions · cloudwatch<br/>cloudwatchlogs · bedrock"]
        end

        store[("In-memory store<br/>per-service state<br/>+ trail (cap 5000)")]
    end

    disk[("S3 objects on disk<br/>~/.mockcloud/s3/")]
    ddbdisk[("DynamoDB snapshot<br/>~/.mockcloud/dynamodb/")]

    sdk -->|HTTP| aws4566
    browser -->|"/mockcloud/*"| aws4566
    browser -->|static| ui4567

    aws4566 --> internal
    aws4566 --> dispatcher
    internal --> store

    dispatcher --> services
    services --> store

    sns -->|fan-out| lambda
    sns -->|fan-out| sqs
    eb -->|target| lambda
    eb -->|target| sqs
    eb -->|re-publish| sns
    ddbs -->|trigger| lambda
    apigw -->|"AWS_PROXY invoke"| lambda

    s3svc <-->|persist / hydrate| disk
    others <-->|"persist / hydrate (dynamodb)"| ddbdisk
```

Solid edges are synchronous HTTP requests or in-process calls (the cross-service fan-out arrows fire in-process via a shared `invokeLambda` / `enqueueMessage` helper).

### Source layout

```
src/
├── index.js          — HTTP servers, body draining, CORS
├── dispatcher.js     — Routes AWS API calls to service handlers
├── router.js         — /mockcloud/* UI API router
├── store.js          — In-memory state, CloudWatch ring buffer
├── middleware/       — Response helpers (XML, JSON, body)
├── routes/           — UI API handlers (one per service)
└── services/         — AWS API handlers (one per service)
    └── dynamodb/     — expression engine, update engine, persistence
ui/
├── vite.config.js    — Proxies /mockcloud → :4566
└── src/
    ├── App.jsx       — Root, live service counts
    ├── api.js        — Fetch wrapper for all UI calls
    └── pages/        — One page per service
```

---

## Contributing

PRs welcome. Services are isolated — adding one means dropping a file in `src/services/`
and `src/routes/` and registering it in `routes/index.js`. New behaviour should come with
an SDK-driven test in `tests/`.

```bash
git clone https://github.com/mockcloud/mockcloud
cd mockcloud
npm install
npm --prefix ui install   # console UI dependencies
npm run dev        # API with --watch
# separate terminal:
npm run ui:dev     # Vite dev server with HMR
```

---

## License

MIT — do whatever you want with it.
