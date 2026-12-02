#!/usr/bin/env node

import { readFile } from 'node:fs/promises'
import { isDeepStrictEqual } from 'node:util'

const args = new Map()
const booleanFlags = new Set(['apply', 'include-deprecated', 'baseline'])
for (let i = 2; i < process.argv.length; i += 1) {
  const value = process.argv[i]
  if (!value.startsWith('--')) continue
  const [key, inline] = value.slice(2).split('=', 2)
  args.set(key, booleanFlags.has(key) ? inline ?? true : inline ?? process.argv[++i])
}

const catalogPath = args.get('catalog') ?? new URL('./catalog.json', import.meta.url).pathname
const provider = args.get('provider')
const supportedProviders = ['openai', 'anthropic', 'google', 'deepseek', 'xai', 'moonshotai']
const baseURL = (args.get('base-url') ?? 'http://127.0.0.1:3000').replace(/\/$/, '')
const token = args.get('token') ?? process.env.NEWAPI_ACCESS_TOKEN
const apply = args.has('apply')
const includeDeprecated = args.has('include-deprecated')
const useBaseline = args.has('baseline')
const requestedModels = new Set((args.get('models') ?? '').split(',').map((value) => value.trim()).filter(Boolean))
if (useBaseline && !requestedModels.size) throw new Error('--baseline requires an explicit --models allowlist')

if (!provider) throw new Error(`--provider is required (${supportedProviders.join(', ')}, or all)`)
if (provider !== 'all' && !supportedProviders.includes(provider)) throw new Error(`unsupported provider: ${provider}`)
if (apply && !token) throw new Error('--token or NEWAPI_ACCESS_TOKEN is required with --apply')

const catalog = JSON.parse(await readFile(catalogPath, 'utf8'))
const selectedProviders = provider === 'all' ? supportedProviders : [provider]
for (const selected of selectedProviders) {
  if (!catalog.providers?.[selected]) throw new Error(`provider ${selected} is absent from catalog`)
}
const catalogModels = new Set(selectedProviders.flatMap((selected) => catalog.providers[selected].models.map((model) => model.id)))
for (const model of requestedModels) {
  if (!catalogModels.has(model)) throw new Error(`requested model ${model} is absent from selected providers; refresh/review the catalog`)
}

const headers = { Accept: 'application/json' }
if (token) headers.Authorization = `Bearer ${token}`

async function findModelMetadata(name) {
  let seen = 0
  for (let page = 1; ; page += 1) {
    const query = new URLSearchParams({ keyword: name, p: String(page), page_size: '100' })
    const response = await fetch(`${baseURL}/api/models/search?${query}`, { headers })
    const body = await response.json()
    if (!response.ok || body.success !== true || !Array.isArray(body.data?.items) || !Number.isSafeInteger(body.data?.total)) {
      throw new Error(`model metadata lookup failed for ${name}: HTTP ${response.status} ${body.message ?? 'invalid response'}`)
    }
    const exact = body.data.items.find((item) => item.model_name === name && item.name_rule === 0 && item.id > 0)
    if (exact) return exact
    seen += body.data.items.length
    if (seen >= body.data.total) return null
    if (!body.data.items.length) throw new Error(`model metadata pagination incomplete for ${name}`)
  }
}

const modelsResponse = await fetch(`${baseURL}/api/channel/models_enabled`, { headers })
if (!modelsResponse.ok) throw new Error(`GET enabled models failed: HTTP ${modelsResponse.status} ${await modelsResponse.text()}`)
const modelsEnvelope = await modelsResponse.json()
if (modelsEnvelope.success === false || !Array.isArray(modelsEnvelope.data)) throw new Error('GET enabled models returned an invalid envelope')
const enabledModels = new Set(modelsEnvelope.data ?? [])
const selectedModels = selectedProviders.flatMap((selected) => catalog.providers[selected].models)
  .filter((model) => !requestedModels.size || requestedModels.has(model.id))
const query = new URLSearchParams()
for (const model of new Set([...enabledModels, ...selectedModels.filter((model) => model.metadata).map((model) => model.id)])) query.append('model', model)
const snapshotResponse = await fetch(`${baseURL}/api/option/model_pricing?${query}`, { headers })
if (!snapshotResponse.ok) throw new Error(`GET model pricing snapshot failed: HTTP ${snapshotResponse.status} ${await snapshotResponse.text()}`)
const envelope = await snapshotResponse.json()
if (envelope.success === false) throw new Error(`GET model pricing failed: ${envelope.message ?? 'unsuccessful response'}`)
const snapshot = envelope.data ?? envelope
if (!Array.isArray(snapshot.entries)) throw new Error('GET model pricing response has no data.entries')

const entries = new Map(snapshot.entries.map((entry) => [entry.model_name, entry]))
const changes = []
const skipped = []
const baselineAssumptions = {}
const modelCreations = []
const modelRecords = []
const pricingLimitations = {}
for (const selected of selectedProviders) for (const model of catalog.providers[selected].models) {
  if (requestedModels.size && !requestedModels.has(model.id)) continue
  const baseline = useBaseline ? model.baseline : null
  const expression = baseline?.expression ?? model.expression
  if (baseline) baselineAssumptions[model.id] = baseline
  if (!baseline && !includeDeprecated && ['deprecated', 'retired'].includes(model.status)) {
    skipped.push(`${model.id}: deprecated`)
    continue
  }
  if ((!baseline && model.classification !== 'expression') || !expression) {
    skipped.push(`${model.id}: ${model.reason}`)
    continue
  }
  if (model.pricing_limitations?.length) pricingLimitations[model.id] = model.pricing_limitations
  if (model.metadata) {
    const existing = await findModelMetadata(model.id)
    modelRecords.push({ model_name: model.id, state: existing ? 'existing' : 'create', enabled_by_channel: enabledModels.has(model.id) })
    if (!existing) modelCreations.push({ ...model.metadata, model_name: model.id })
  }
  const current = entries.get(model.id)
  if (!enabledModels.has(model.id) && !model.metadata) {
    skipped.push(`${model.id}: not enabled by any channel in NewAPI`)
    continue
  }
  if (!current) {
    if (model.metadata) throw new Error(`pricing snapshot omitted explicitly requested model ${model.id}`)
    skipped.push(`${model.id}: absent from pricing snapshot`)
    continue
  }
  const configured = current.configured ?? {}
  const currentExpression = current.effective?.['billing_setting.billing_expr']
  if (currentExpression === expression && configured['billing_setting.billing_mode'] === 'tiered_expr') {
    skipped.push(`${model.id}: already equal`)
    continue
  }
  changes.push({
    model_name: model.id,
    expected_version: current.version,
    pricing: {
      ...configured,
      'billing_setting.billing_mode': 'tiered_expr',
      'billing_setting.billing_expr': expression,
    },
  })
}

for (const change of changes) {
  const previewResponse = await fetch(`${baseURL}/api/option/model_pricing/preview`, {
    method: 'POST',
    headers: { ...headers, 'Content-Type': 'application/json' },
    body: JSON.stringify({ model_name: change.model_name, pricing: change.pricing }),
  })
  const previewBody = await previewResponse.json().catch(() => ({}))
  if (!previewResponse.ok || previewBody.success === false) {
    throw new Error(`pricing preview rejected ${change.model_name}: HTTP ${previewResponse.status} ${previewBody.message ?? JSON.stringify(previewBody)}`)
  }
}

const officialSources = Object.fromEntries(selectedProviders.flatMap((selected) => catalog.providers[selected].models)
  .filter((model) => model.official_sources && (!requestedModels.size || requestedModels.has(model.id)))
  .map((model) => [model.id, model.official_sources]))
console.log(JSON.stringify({ provider: selectedProviders, source: catalog.source, official_sources: officialSources, baseline_assumptions: baselineAssumptions, pricing_limitations: pricingLimitations, model_records: modelRecords, model_creations: modelCreations, changes, skipped }, null, 2))
if (!apply || (changes.length === 0 && modelCreations.length === 0)) {
  console.error(apply ? 'nothing to apply' : 'dry-run only; repeat with --apply to create missing model records and PATCH pricing')
  process.exit(0)
}

// Metadata creation and pricing are separate APIs. Never claim that both are
// atomic. After a partial failure, re-run to reconcile exact existing records.
for (const creation of modelCreations) {
  let failure = null
  try {
    const response = await fetch(`${baseURL}/api/models/`, {
      method: 'POST',
      headers: { ...headers, 'Content-Type': 'application/json' },
      body: JSON.stringify(creation),
    })
    const body = await response.json()
    if (!response.ok || body.success !== true) failure = `HTTP ${response.status} ${body.message ?? 'unsuccessful response'}`
  } catch (error) {
    failure = error.message
  }
  const saved = await findModelMetadata(creation.model_name)
  if (!saved) throw new Error(`model creation not verified for ${creation.model_name}: ${failure ?? 'record missing'}; pricing not patched, re-run to reconcile`)
  console.error(`verified independent model record: ${creation.model_name}`)
}

if (changes.length > 0) {
  const patch = await fetch(`${baseURL}/api/option/model_pricing`, {
    method: 'PATCH',
    headers: { ...headers, 'Content-Type': 'application/json' },
    body: JSON.stringify({ changes }),
  })
  const patchBody = await patch.json().catch(() => ({}))
  if (!patch.ok || patchBody.success === false) {
    throw new Error(`PATCH model pricing failed: HTTP ${patch.status} ${patchBody.message ?? JSON.stringify(patchBody)}`)
  }
  const verifyResponse = await fetch(`${baseURL}/api/option/model_pricing?${query}`, { headers })
  if (!verifyResponse.ok) throw new Error(`pricing verification GET failed: HTTP ${verifyResponse.status} ${await verifyResponse.text()}`)
  const verifyEnvelope = await verifyResponse.json()
  const verified = new Map((verifyEnvelope.data ?? verifyEnvelope).entries.map((entry) => [entry.model_name, entry]))
  const mismatches = changes.filter((change) => {
    const entry = verified.get(change.model_name)
    return entry?.effective?.['billing_setting.billing_expr'] !== change.pricing['billing_setting.billing_expr'] ||
      entry?.effective?.['billing_setting.billing_mode'] !== 'tiered_expr' ||
      !isDeepStrictEqual(entry?.configured, change.pricing)
  })
  if (mismatches.length) throw new Error(`pricing verification mismatch: ${mismatches.map((item) => item.model_name).join(', ')}`)
  console.error(`applied ${changes.length} model pricing changes atomically`)
}
for (const record of modelRecords) {
  if (!await findModelMetadata(record.model_name)) throw new Error(`final model verification failed for ${record.model_name}`)
  if (!record.enabled_by_channel) console.error(`${record.model_name}: model record and pricing saved; add this exact ID to a channel to make it routable`)
}
