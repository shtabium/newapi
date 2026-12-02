# Model pricing catalog

`catalog.json` is a dated snapshot of `models.dev/api.json` for OpenAI, Anthropic, Google, DeepSeek, xAI and Moonshot AI. Explicitly reviewed records are kept in `official-overrides.json`, with the original provider URL, date and limitations. Prices are USD per 1M tokens.

Only `classification: "expression"` entries are eligible for the normal automatic import. The importer uses each pricing snapshot entry's `version` as `expected_version`, preserves the complete existing model draft (including plugin variants), and submits one atomic pricing patch. It never writes SQL. Ordinary catalog entries still require an enabled channel.

## Independent DeepSeek and Kimi records

`gpt-6-luna`, `deepseek-v4.1-flash` and `kimi-k3.1-pro` are independent exact model IDs. The importer creates their missing metadata records through `POST /api/models/` and assigns pricing even before a channel is connected. Existing records, descriptions, visibility and channel mappings are preserved. It never creates aliases or rewrites the upstream ID. `gpt-6-luna` uses the official OpenAI tariff and its 272k context tier, corroborated by the current models.dev snapshot.

```sh
NEWAPI_ACCESS_TOKEN='...' node ops/model-pricing/apply-pricing.mjs \
  --base-url http://127.0.0.1:3000 --provider all \
  --models deepseek-v4.1-flash,kimi-k3.1-pro --apply
```

Omit `--apply` to preview both `model_creations` and pricing `changes`, with no writes. The explicit model snapshot includes these IDs even when no channel enables them. A stored model without a connected channel appears in administration but cannot serve inference until its exact ID is added to an appropriate channel.

DeepSeek uses the official V4.1 Flash tariff as the requested baseline under `deepseek-v4.1-flash`: Monday–Friday 09:00–12:00 and 14:00–18:00 in Asia/Shanghai are peak; other times are off-peak. Prices per million input/output/cache-hit tokens are $0.30/$1.20/$0.006 at peak and $0.15/$0.60/$0.003 off-peak. Chinese public-holiday exceptions are not implemented. This pricing choice does not assert that a reseller's invoice matches DeepSeek's official tariff.

Kimi stores the official standard expression with separate `cc` (5m, $2/MTok) and `cc1h` (1h, $4/MTok), plus input $2, output $10 and cache hit $0.20. NewAPI supports those variables. Exact settlement still requires the adapter to supply the corresponding usage counters; the inspected Chat/Responses adapter does not consume Kimi-specific TTL response headers. This does not block record creation; the plan reports it under `pricing_limitations`.

Metadata creation and pricing use separate APIs and are **not one atomic transaction**. All price expressions are previewed before any mutation. Each missing record is created once and verified by exact lookup; a lost POST response is reconciled by lookup, not blindly retried. A failed creation stops before the pricing PATCH. A later pricing conflict can leave successfully created metadata; re-running preserves it and resumes pricing without duplicates. The pricing PATCH itself remains atomic and version-checked.

`grok-4` and `gemini-3.1-flash-lite-preview` still have explicit historical/baseline expressions and remain blocked by default. Apply those only after reviewing their source and actual upstream behavior:

```sh
NEWAPI_ACCESS_TOKEN='...' node ops/model-pricing/apply-pricing.mjs \
  --base-url http://127.0.0.1:3000 --provider all \
  --models grok-4,gemini-3.1-flash-lite-preview \
  --baseline --apply
```

`--baseline` requires `--models` to be explicit and prints the assumptions in `baseline_assumptions`. It does not change a channel's model mapping or implement provider-specific cache headers/holiday calendars.

Dry run:

```sh
node ops/model-pricing/apply-pricing.mjs --base-url http://127.0.0.1:3000 --provider all
```

Apply after reviewing the dry run:

```sh
NEWAPI_ACCESS_TOKEN='...' node ops/model-pricing/apply-pricing.mjs --base-url http://127.0.0.1:3000 --provider all --apply
```

Use `--models a,b` for an explicit allowlist and `--include-deprecated` only when historical models are intentionally maintained. Refresh the snapshot before a later update:

```sh
curl -fsSL https://models.dev/api.json -o /tmp/models-dev.json
node ops/model-pricing/generate-catalog.mjs --input /tmp/models-dev.json --output ops/model-pricing/catalog.json
```

The source does not safely express image/video per-unit prices, batch/flex/priority discounts, cache storage, tool charges, managed sessions, or all provider-specific audio semantics. Those entries remain in the catalog for review and are deliberately skipped by the importer.
