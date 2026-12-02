#!/usr/bin/env node

import { createHash } from 'node:crypto'
import { readFile, writeFile } from 'node:fs/promises'

const args = new Map()
for (let i = 2; i < process.argv.length; i += 1) {
  const value = process.argv[i]
  if (!value.startsWith('--')) continue
  const [key, inline] = value.slice(2).split('=', 2)
  args.set(key, inline ?? process.argv[++i])
}

const inputPath = args.get('input') ?? '/tmp/models-dev.json'
const outputPath = args.get('output') ?? new URL('./catalog.json', import.meta.url).pathname
const raw = await readFile(inputPath, 'utf8')
const source = JSON.parse(raw)
const overridesPath = args.get('overrides') ?? new URL('./official-overrides.json', import.meta.url).pathname
const overridesRaw = await readFile(overridesPath, 'utf8')
const overrides = JSON.parse(overridesRaw)
if (overrides.schema_version !== 1 || !Array.isArray(overrides.models)) throw new Error('invalid official overrides')
const providers = ['openai', 'anthropic', 'google', 'deepseek', 'xai']

function number(value) {
  return typeof value === 'number' && Number.isFinite(value) ? value : null
}

function componentTerms(cost) {
  const terms = [`p * ${cost.input}`, `c * ${cost.output}`]
  if (number(cost.cache_read) !== null) terms.push(`cr * ${cost.cache_read}`)
  if (number(cost.cache_write) !== null) terms.push(`cc * ${cost.cache_write}`)
  if (number(cost.input_audio) !== null) terms.push(`ai * ${cost.input_audio}`)
  if (number(cost.output_audio) !== null) terms.push(`ao * ${cost.output_audio}`)
  return terms.join(' + ')
}

function normalizeModel(id, model) {
  const cost = model.cost
  const input = model.modalities?.input ?? []
  const output = model.modalities?.output ?? []
  let classification = 'manual'
  let reason = 'missing or non-token pricing'
  let expression = null

  if (cost && number(cost.input) !== null && number(cost.output) !== null) {
    const outputTokenPriced = output.every((modality) => modality === 'text' || (modality === 'audio' && number(cost.output_audio) !== null))
    const audioInputPriced = !input.includes('audio') || number(cost.input_audio) !== null
    if (id.startsWith('deepseek-')) {
      reason = 'models.dev omits DeepSeek peak/off-peak schedule; preserve NewAPI built-in pricing expression'
    } else if (outputTokenPriced && audioInputPriced) {
      const tier = cost.tiers?.[0]
      if (tier?.tier?.type === 'context' && number(tier.tier.size) !== null) {
        expression = `len <= ${tier.tier.size} ? tier("standard", ${componentTerms(cost)}) : tier("long_context", ${componentTerms(tier)})`
        classification = 'expression'
        reason = 'token/cache/context-tier pricing'
      } else {
        expression = `tier("standard", ${componentTerms(cost)})`
        classification = 'expression'
        reason = input.includes('audio') ? 'token/audio/cache pricing' : 'token/cache pricing'
      }
    } else if (!outputTokenPriced) {
      reason = 'image/video/audio output or per-unit semantics require manual pricing'
    } else {
      reason = 'source does not provide a separate audio input token price'
    }
  }

  return {
    id,
    name: model.name ?? id,
    status: model.status ?? 'active',
    release_date: model.release_date ?? null,
    modalities: model.modalities ?? {},
    cost: model.cost ?? null,
    classification,
    reason,
    expression,
  }
}

const catalog = {
  schema_version: 1,
  generated_at: new Date().toISOString(),
  source: {
    name: 'models.dev',
    url: 'https://models.dev/api.json',
    snapshot_sha256: createHash('sha256').update(raw).digest('hex'),
    official_overrides: {
      checked_at: overrides.checked_at,
      sha256: createHash('sha256').update(overridesRaw).digest('hex'),
      urls: [...new Set(overrides.models.flatMap((model) => model.official_sources.map((entry) => entry.url)))],
    },
    provider_docs: Object.fromEntries(providers.map((provider) => [provider, source[provider]?.doc ?? null])),
    units: 'USD per 1M tokens where supplied by source',
    caveats: [
      'Provider identity is preserved; do not choose the cheapest price across providers.',
      'Non-token modalities and request/storage/session prices are excluded from automatic import.',
      'Per-model official_sources supersede models.dev for explicitly reviewed entries.',
      'The catalog is a source snapshot. Re-run the generator before a later production update.',
    ],
  },
  providers: {},
}

for (const provider of providers) {
  const entry = source[provider]
  catalog.providers[provider] = {
    name: entry?.name ?? provider,
    models: Object.entries(entry?.models ?? {})
      .map(([id, model]) => normalizeModel(id, model))
      .sort((a, b) => a.id.localeCompare(b.id)),
  }
}

const seenOverrides = new Set()
for (const { provider, ...override } of overrides.models) {
  const key = `${provider}/${override.id}`
  if (seenOverrides.has(key)) throw new Error(`duplicate official override: ${key}`)
  seenOverrides.add(key)
  if (!provider || !override.id || !override.official_sources?.length) throw new Error(`incomplete official override: ${key}`)
  const entry = catalog.providers[provider] ??= { name: source[provider]?.name ?? provider, models: [] }
  const index = entry.models.findIndex((model) => model.id === override.id)
  const previous = index >= 0 ? entry.models[index] : normalizeModel(override.id, source[provider]?.models?.[override.id] ?? {})
  const reviewed = { ...previous, ...override }
  if (index >= 0) entry.models[index] = reviewed
  else entry.models.push(reviewed)
  entry.models.sort((a, b) => a.id.localeCompare(b.id))
  catalog.source.provider_docs[provider] ??= override.official_sources[0].url
}

await writeFile(outputPath, `${JSON.stringify(catalog, null, 2)}\n`)
console.error(`wrote ${outputPath}`)
