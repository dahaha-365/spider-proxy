# Deployment (AWS, Serverless Framework v4)

## Components

- **API Gateway HTTP API** (payload format 2.0) with three routes:
  `POST /v1/proxy`, `GET /health`, `GET /v1/capabilities`.
- **Lambda** functions bundled from `apps/gateway` via `deployment/src/*.ts` wrappers.
- Runtime `nodejs24.x`, architecture `arm64`, memory 1024 MB, proxy timeout 28 s,
  health/capabilities timeout 5 s. API Gateway HTTP API Lambda integration cap is
  30 s; target timeout max 24 s; request/response body max 4 MiB.
- No IAM permissions are required by the functions (`iam.role.statements: []`).

## Configuration files

| File | Purpose |
| --- | --- |
| `deployment/serverless.yml` | Main Serverless v4 service definition |
| `deployment/serverless.{dev,staging,prod}.yml` | Per-stage `custom.environmentConfig` |
| `deployment/config/regions.yaml` | Regions to deploy (id, enabled, priority, tags) |
| `deployment/config/environments.yaml` | Environment metadata (name, legacy flag, log level, CORS origins, retention) |

Validate config locally:

```bash
pnpm deploy:validate
node scripts/validate-protocol.mjs
```

## Secrets and environment

`SP_AUTH_KEY_ID` and `SP_AUTH_SECRET` are required by the gateway (fail closed
when empty). Never commit real secrets. Provide them at deploy time through:

- CI environment secrets (`SP_AUTH_KEY_ID`, `SP_AUTH_SECRET`); or
- AWS Systems Manager Parameter Store SecureString / AWS Secrets Manager, resolving
  them into Lambda environment variables at deploy time. Serverless v4
  variables (`${ssm:/spider-proxy/${sls:stage}/auth-secret~true}`) or CloudFormation
  dynamic references can be used; adjust `deployment/serverless.yml` accordingly.

Production should use a dedicated OIDC deploy role, GitHub Environment approval,
separate production secrets, and per-region smoke tests (all in `deploy.yml`).

## Commands

```bash
cd deployment
npm install                          # installs serverless v4 + serverless-esbuild
serverless print --stage dev --region us-east-1
serverless package --stage dev --region us-east-1
serverless deploy --stage dev --region us-east-1
serverless remove --stage dev --region us-east-1
```

Or use the root scripts which iterate enabled regions sequentially:

```bash
pnpm deploy:regions -- --stage dev               # deploys every enabled region
pnpm deploy:regions -- --stage dev --region us-east-1
pnpm deploy:regions -- --stage dev --dry-run     # prints commands only
pnpm deploy:collect -- --stage dev               # writes deployment/endpoints.dev.json
pnpm deploy:smoke   -- --stage dev               # health/capabilities + signed proxy smoke
pnpm deploy:remove  -- --stage prod --region us-east-1 --dry-run
```

Set `STAGE`, `SP_AUTH_KEY_ID`, `SP_AUTH_SECRET` in the environment (or pass
`--stage`). `collect-endpoints` uses the AWS CLI
(`aws cloudformation describe-stacks`) to read each stack's `HttpApiUrl` output
and writes an SDK-ready nodes file:

```json
{
  "version": 1,
  "stage": "dev",
  "generatedAt": "...",
  "nodes": [
    { "id": "aws-us-east-1", "region": "us-east-1", "endpoint": "https://...", "enabled": true, "weight": 100 }
  ]
}
```

Per-region failures are reported individually and do not discard successes from
other regions; the scripts exit non-zero if any region failed.

## CI/CD

- `.github/workflows/ci.yml`, `gateway.yml`, `protocol.yml`, `sdk-*.yml`,
  `integration.yml` — pull request / push validation.
- `.github/workflows/release.yml` — builds SDK artifacts and publishes on `v*` tags
  (npm, PyPI trusted publishing, crates.io; PHP via Packagist tag hook).
- `.github/workflows/deploy.yml` — manual `workflow_dispatch` for
  `staging`/`prod` with GitHub Environment approval, AWS OIDC role, multi-region
  deploy, endpoint collection, smoke test and artifact upload. Production is never
  deployed from pull requests.

Note: the workflow files use actions pinned by major version tags as a readable
skeleton; before formal production use, pin actions to reviewed commit SHAs and
commit ecosystem lockfiles.

## Operational notes

- Health checks only report function liveness; they never probe target websites.
- Costs: multi-region Lambda egress, API Gateway requests and cross-region data
  transfer are billed separately.
- Rollback: redeploy the previous commit per region with `serverless deploy`, or
  remove a region with `pnpm deploy:remove -- --stage <stage> --region <region>`.
- 4 MiB buffering is intentional for v1; large downloads require a separate S3
  or response-streaming design.
