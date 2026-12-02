import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { createServer } from 'node:http'
import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import { runInNewContext } from 'node:vm'

const importer = new URL('./apply-pricing.mjs', import.meta.url).pathname
const generator = new URL('./generate-catalog.mjs', import.meta.url).pathname
const catalog = JSON.parse(await readFile(new URL('./catalog.json', import.meta.url)))
const requested = ['grok-4', 'gemini-3.5-flash-lite', 'gemini-3.1-flash-lite-preview', 'kimi-k3.1-pro', 'deepseek-v4.1-flash']

function run(script, args, env = {}) {
  return new Promise((resolve, reject) => {
    const child = spawn(process.execPath, [script, ...args], { env: { ...process.env, NEWAPI_ACCESS_TOKEN: '', ...env } })
    let stdout = ''
    let stderr = ''
    child.stdout.on('data', (chunk) => { stdout += chunk })
    child.stderr.on('data', (chunk) => { stderr += chunk })
    child.on('error', reject)
    child.on('close', (code) => resolve({ code, stdout, stderr }))
  })
}

async function fixture(t, { rejectPreview = false, conflict = false, dropConfigured = false, disabled = [], failCreate = false, lostCreateReply = false } = {}) {
  const entries = requested.map((model_name) => ({
    model_name, version: 'before',
    configured: { ModelRatio: 99, 'billing_setting.plugin_billing_expr': { retained: 'tier("old", u("tokens"))' } },
    effective: {},
  }))
  const previews = []
  const patches = []
  const metadata = new Map()
  const creations = []
  const server = createServer(async (req, res) => {
    let raw = ''
    for await (const chunk of req) raw += chunk
    const body = raw ? JSON.parse(raw) : null
    res.setHeader('Content-Type', 'application/json')
    if (req.url === '/api/channel/models_enabled') return res.end(JSON.stringify({ success: true, data: requested.filter((name) => !disabled.includes(name)) }))
    if (req.url.startsWith('/api/models/search?')) {
      const name = new URL(req.url, 'http://fixture').searchParams.get('keyword')
      const items = metadata.has(name) ? [metadata.get(name)] : []
      return res.end(JSON.stringify({ success: true, data: { items, total: items.length } }))
    }
    if (req.method === 'POST' && req.url === '/api/models/') {
      creations.push(body)
      assert.equal(req.headers.authorization, 'Bearer fixture-token')
      if (failCreate) return res.end(JSON.stringify({ success: false, message: 'creation rejected' }))
      metadata.set(body.model_name, { ...body, id: metadata.size + 1 })
      if (lostCreateReply) { req.socket.destroy(); return }
      return res.end(JSON.stringify({ success: true, data: metadata.get(body.model_name) }))
    }
    if (req.url.startsWith('/api/option/model_pricing?')) return res.end(JSON.stringify({ success: true, data: { entries } }))
    if (req.url.endsWith('/preview')) {
      previews.push(body)
      if (rejectPreview) res.statusCode = 400
      return res.end(JSON.stringify({ success: !rejectPreview, message: 'preview' }))
    }
    if (req.method === 'PATCH') {
      patches.push(body)
      assert.equal(req.headers.authorization, 'Bearer fixture-token')
      if (conflict) { res.statusCode = 409; return res.end(JSON.stringify({ success: false, message: 'version conflict' })) }
      for (const change of body.changes) {
        const entry = entries.find((entry) => entry.model_name === change.model_name)
        assert.equal(change.expected_version, entry.version)
        entry.configured = dropConfigured ? {} : change.pricing
        entry.effective = change.pricing
        entry.version = 'after'
      }
      return res.end(JSON.stringify({ success: true }))
    }
    res.statusCode = 404
    res.end('{}')
  })
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve))
  t.after(() => new Promise((resolve) => server.close(resolve)))
  const args = ['--base-url', `http://127.0.0.1:${server.address().port}`, '--provider', 'all', '--models', requested.join(',')]
  return { args, entries, previews, patches, metadata, creations }
}

test('official entries distinguish a uniform audio tariff, retired IDs and unverified aliases', () => {
  const models = Object.values(catalog.providers).flatMap((entry) => entry.models)
  for (const id of requested) assert.ok(models.find((entry) => entry.id === id)?.official_sources.length)
  const luna = models.find((entry) => entry.id === 'gpt-6-luna')
  assert.ok(luna?.official_sources.length)
  assert.equal(luna.expression, 'len <= 272000 ? tier("standard", p * 0.1 + c * 0.5 + cr * 0.01 + cc * 0.125) : tier("long_context", p * 0.2 + c * 0.75 + cr * 0.02 + cc * 0.25)')
  assert.equal(luna.metadata.name_rule, 0)
  assert.equal(luna.metadata.status, 1)
  const gemini = models.find((entry) => entry.id === 'gemini-3.5-flash-lite')
  assert.equal(gemini.expression, 'tier("standard", p * 0.3 + c * 2.5 + cr * 0.03)')
  assert.ok(gemini.modalities.input.includes('audio'))
  assert.equal(gemini.cost.input, 0.3)
  for (const id of ['grok-4', 'gemini-3.1-flash-lite-preview']) assert.equal(models.find((entry) => entry.id === id).expression, null)
  for (const id of ['deepseek-v4.1-flash', 'kimi-k3.1-pro']) {
    const model = models.find((entry) => entry.id === id)
    assert.equal(model.classification, 'expression')
    assert.ok(model.expression)
    assert.equal(model.metadata.name_rule, 0)
  }
  assert.equal(models.find((entry) => entry.id === 'kimi-k3.1-pro').cost.cache_write_1h, 4)
})

test('generator keeps official overrides when models.dev data is incomplete', async (t) => {
  const dir = await mkdtemp(join(tmpdir(), 'newapi-pricing-'))
  t.after(() => rm(dir, { recursive: true, force: true }))
  const input = join(dir, 'input.json')
  const output = join(dir, 'output.json')
  await writeFile(input, JSON.stringify({ google: { models: { 'gemini-3.5-flash-lite': { cost: { input: 999, output: 999 } } } } }))
  const result = await run(generator, ['--input', input, '--output', output])
  assert.equal(result.code, 0, result.stderr)
  const generated = JSON.parse(await readFile(output))
  assert.equal(generated.providers.google.models.find((m) => m.id === 'gemini-3.5-flash-lite').cost.input, 0.3)
  assert.equal(generated.providers.moonshotai.models[0].cost.cache_write_1h, 4)
})

test('dry-run previews only verified pricing, retains all configured keys and never patches', async (t) => {
  const f = await fixture(t)
  const result = await run(importer, [...f.args, '--include-deprecated'])
  assert.equal(result.code, 0, result.stderr)
  const plan = JSON.parse(result.stdout)
  assert.equal(plan.changes.length, 3)
  assert.equal(plan.changes[0].model_name, 'gemini-3.5-flash-lite')
  assert.deepEqual(plan.changes[0].pricing['billing_setting.plugin_billing_expr'], f.entries[0].configured['billing_setting.plugin_billing_expr'])
  assert.equal(plan.changes[0].pricing.ModelRatio, 99)
  assert.equal(plan.skipped.length, 2)
  assert.equal(f.previews.length, 3)
  assert.equal(plan.model_creations.length, 2)
  assert.equal(f.creations.length, 0)
  assert.equal(f.patches.length, 0)
})

test('baseline mode requires an explicit allowlist and only plans reviewed baselines', async (t) => {
  const f = await fixture(t)
  const result = await run(importer, f.args.filter((arg, index) => arg !== '--models' && f.args[index - 1] !== '--models').concat('--baseline'))
  assert.notEqual(result.code, 0)
  assert.match(result.stderr, /requires an explicit --models allowlist/)
  assert.equal(f.previews.length, 0)
  assert.equal(f.patches.length, 0)

  const baseline = await run(importer, [...f.args, '--baseline', '--models', requested.filter((id) => id !== 'gemini-3.5-flash-lite').join(',')])
  assert.equal(baseline.code, 0, baseline.stderr)
  const plan = JSON.parse(baseline.stdout)
  assert.deepEqual(plan.changes.map((change) => change.model_name).sort(), [
    'deepseek-v4.1-flash',
    'gemini-3.1-flash-lite-preview',
    'grok-4',
    'kimi-k3.1-pro',
  ].sort())
  assert.equal(plan.baseline_assumptions['kimi-k3.1-pro'].expression, 'tier("baseline_5m_cache", p * 2 + c * 10 + cr * 0.2 + cc * 2 + cc1h * 4)')
  assert.match(plan.baseline_assumptions['deepseek-v4.1-flash'].expression, /^weekday\("Asia\/Shanghai"\)/)
  assert.equal(f.previews.length, 4)
  assert.equal(f.patches.length, 0)
})

test('apply is atomic and a second run produces no additional patch', async (t) => {
  const f = await fixture(t)
  const args = [...f.args, '--apply']
  const env = { NEWAPI_ACCESS_TOKEN: 'fixture-token' }
  const first = await run(importer, args, env)
  assert.equal(first.code, 0, first.stderr)
  assert.equal(f.patches.length, 1)
  assert.equal(f.patches[0].changes.length, 3)
  assert.deepEqual(f.creations.map((item) => item.model_name).sort(), ['deepseek-v4.1-flash', 'kimi-k3.1-pro'])
  const second = await run(importer, args, env)
  assert.equal(second.code, 0, second.stderr)
  assert.equal(JSON.parse(second.stdout).changes.length, 0)
  assert.equal(f.patches.length, 1)
  assert.equal(f.creations.length, 2)
})

test('failed preview stops before any PATCH', async (t) => {
  const f = await fixture(t, { rejectPreview: true })
  const result = await run(importer, [...f.args, '--apply'], { NEWAPI_ACCESS_TOKEN: 'fixture-token' })
  assert.notEqual(result.code, 0)
  assert.match(result.stderr, /preview rejected/)
  assert.equal(f.patches.length, 0)
  assert.equal(f.creations.length, 0)
})

test('version conflict fails without retrying a possibly changed configuration', async (t) => {
  const f = await fixture(t, { conflict: true })
  const result = await run(importer, [...f.args, '--apply'], { NEWAPI_ACCESS_TOKEN: 'fixture-token' })
  assert.notEqual(result.code, 0)
  assert.match(result.stderr, /version conflict/)
  assert.equal(f.patches.length, 1)
})

test('verification detects loss of configured settings after a reported successful PATCH', async (t) => {
  const f = await fixture(t, { dropConfigured: true })
  const result = await run(importer, [...f.args, '--apply'], { NEWAPI_ACCESS_TOKEN: 'fixture-token' })
  assert.notEqual(result.code, 0)
  assert.match(result.stderr, /verification mismatch/)
})

test('an explicitly requested unknown ID fails visibly before accessing any server', async () => {
  const result = await run(importer, ['--provider', 'all', '--models', 'unknown-model', '--base-url', 'http://127.0.0.1:1'])
  assert.notEqual(result.code, 0)
  assert.match(result.stderr, /absent from selected providers/)
})

test('independent records and pricing are saved even without an enabled channel', async (t) => {
  const f = await fixture(t, { disabled: ['kimi-k3.1-pro', 'deepseek-v4.1-flash'] })
  const result = await run(importer, [...f.args, '--models', 'deepseek-v4.1-flash,kimi-k3.1-pro', '--apply'], { NEWAPI_ACCESS_TOKEN: 'fixture-token' })
  assert.equal(result.code, 0, result.stderr)
  assert.equal(f.creations.length, 2)
  assert.equal(f.patches[0].changes.length, 2)
  assert.match(result.stderr, /add this exact ID to a channel/)
  for (const creation of f.creations) {
    assert.equal(creation.name_rule, 0)
    assert.equal(creation.status, 1)
    assert.equal(creation.sync_official, 0)
    assert.equal(Object.hasOwn(creation, 'model_mapping'), false)
  }
  const deepseek = f.patches[0].changes.find((item) => item.model_name === 'deepseek-v4.1-flash')
  assert.match(deepseek.pricing['billing_setting.billing_expr'], /tier\("peak"/)
})

test('missing metadata is repaired when the model pricing is already equal', async (t) => {
  const f = await fixture(t)
  const args = [...f.args, '--models', 'kimi-k3.1-pro', '--apply']
  const env = { NEWAPI_ACCESS_TOKEN: 'fixture-token' }
  assert.equal((await run(importer, args, env)).code, 0)
  f.metadata.clear()
  const second = await run(importer, args, env)
  assert.equal(second.code, 0, second.stderr)
  assert.equal(f.creations.length, 2)
  assert.equal(f.patches.length, 1)
  assert.equal(JSON.parse(second.stdout).changes.length, 0)
})

test('rejected metadata creation stops before pricing is patched', async (t) => {
  const f = await fixture(t, { failCreate: true })
  const result = await run(importer, [...f.args, '--apply'], { NEWAPI_ACCESS_TOKEN: 'fixture-token' })
  assert.notEqual(result.code, 0)
  assert.match(result.stderr, /model creation not verified/)
  assert.equal(f.patches.length, 0)
})

test('lost creation response is reconciled by exact metadata lookup without a duplicate POST', async (t) => {
  const f = await fixture(t, { lostCreateReply: true })
  const result = await run(importer, [...f.args, '--models', 'kimi-k3.1-pro', '--apply'], { NEWAPI_ACCESS_TOKEN: 'fixture-token' })
  assert.equal(result.code, 0, result.stderr)
  assert.equal(f.creations.length, 1)
  assert.equal(f.metadata.size, 1)
  assert.equal(f.patches.length, 1)
})

test('DeepSeek expression selects the official weekday hourly windows and prices cache separately', () => {
  const model = catalog.providers.deepseek.models.find((entry) => entry.id === 'deepseek-v4.1-flash')
  // This expression uses the common JS/expr conditional subset. Evaluate the
  // catalog itself at boundary instants; production also validates it via /preview.
  const cases = [
    ['2026-10-26T00:59:59Z', 'off_peak', 0.753],
    ['2026-10-26T01:00:00Z', 'peak', 1.506],
    ['2026-10-26T03:59:59Z', 'peak', 1.506],
    ['2026-10-26T04:00:00Z', 'off_peak', 0.753],
    ['2026-10-26T05:59:59Z', 'off_peak', 0.753],
    ['2026-10-26T06:00:00Z', 'peak', 1.506],
    ['2026-10-26T09:59:59Z', 'peak', 1.506],
    ['2026-10-26T10:00:00Z', 'off_peak', 0.753],
    ['2026-10-30T06:00:00Z', 'peak', 1.506],
    ['2026-10-31T06:00:00Z', 'off_peak', 0.753],
    ['2026-11-01T06:00:00Z', 'off_peak', 0.753],
  ]
  for (const [instant, expectedTier, dollars] of cases) {
    const beijing = new Date(Date.parse(instant) + 8 * 60 * 60 * 1000)
    let selectedTier
    const total = runInNewContext(model.expression, {
      p: 1000000, c: 1000000, cr: 1000000,
      weekday: (tz) => { assert.equal(tz, 'Asia/Shanghai'); return beijing.getUTCDay() },
      hour: (tz) => { assert.equal(tz, 'Asia/Shanghai'); return beijing.getUTCHours() },
      tier: (name, amount) => { selectedTier = name; return amount },
    })
    assert.equal(selectedTier, expectedTier, instant)
    assert.ok(Math.abs(total / 1000000 - dollars) < 1e-9, instant)
  }
})
