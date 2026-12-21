/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { beforeEach, expect, it, vi } from 'vitest'

import { toIntlLocale } from '@/i18n/languages'
import en from '@/i18n/locales/en.json'
import { api } from '@/lib/api'
import { formatPaymentCurrencyAmount } from '@/lib/currency'

import {
  checkoutLink,
  walletOperation,
  walletRead,
  walletWrite,
} from '../shtabium-api'
import { ShtabiumWallet } from '../shtabium-wallet'
import { WalletError } from '../shtabium-wallet-ui'

vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  getSelf: async () => ({
    success: true,
    data: { quota: 0, used_quota: 0, request_count: 0 },
  }),
}))
vi.mock('@/stores/auth-store', () => {
  const state = { auth: { session: { sid: 'wallet-test-session' } } }
  return {
    useAuthStore: Object.assign(
      (selector: (value: unknown) => unknown) => selector(state),
      { getState: () => state }
    ),
  }
})
vi.mock('../shtabium-api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../shtabium-api')>()),
  walletRead: vi.fn(),
  walletWrite: vi.fn(),
  walletOperation: vi.fn(),
}))

const i18n = createInstance()
const payOrigin = 'https://pay.example.test'
const payLink = `${payOrigin}/pay/${'a'.repeat(43)}`
const quoteId = '5b49c8a6-a1bc-4607-86f0-eaf5c7967364'
const orderId = '523919bb-7a54-45be-9650-53afbf2358f3'

beforeEach(async () => {
  await i18n.use(initReactI18next).init({
    lng: 'en',
    fallbackLng: false,
    nsSeparator: false,
    resources: { en },
    interpolation: { escapeValue: false },
  })
  vi.resetAllMocks()
  sessionStorage.clear()
})

function mountWallet({
  rub = true,
  preferRub = false,
  ordinary = true,
  beta = false,
  rewards = '0',
  connected = true,
}: {
  rub?: boolean
  preferRub?: boolean
  ordinary?: boolean
  beta?: boolean
  rewards?: string
  connected?: boolean
} = {}) {
  let attemptCreated = false
  let transfer: { id: string; state: string } | null = null
  vi.mocked(walletRead).mockImplementation(async (path) => {
    switch (path) {
      case '/policy':
        return {
          enabled: ordinary,
          betaPaymentEnabled: beta,
          amountOptions: [
            { amountUsd: '2', creditUsd: '2', bonusUsd: '0' },
            { amountUsd: '5', creditUsd: '5.50', bonusUsd: '0.50' },
            { amountUsd: '10', creditUsd: '11', bonusUsd: '1' },
            { amountUsd: '20', creditUsd: '20.4', bonusUsd: '0.4' },
            { amountUsd: '500', creditUsd: '525', bonusUsd: '25' },
          ],
          rubEnabled: rub,
          preferRub,
          checkoutOrigin: payOrigin,
          tosRevision: 'wallet-terms-1',
          tosUrl: 'https://wallet.example.test/terms',
          minPaidUsd: '2.00',
          maxPaidUsd: '100000.00',
        }
      case '/orders?limit=20':
      case '/credits?limit=20':
        return { items: [] }
      case '/referrals':
        return {
          linkCode: 'abcdefghijklmnopqrstuvwxyz012345',
          invitedCount: 2,
          earnedUsd: '3.75',
          availableUsd: transfer ? '0' : rewards,
          paidTopupCap: 7,
          copy: { description: { en: 'Served referral terms: 22.5%.' } },
        }
      case `/orders/${orderId}`:
        return {
          id: orderId,
          state: 'awaiting_payment',
          revision: 3,
          creditUsd: '6.25',
          paymentCurrency: 'RUB',
          paymentAmount: '500.50',
          invoiceExpiresAt: attemptCreated
            ? new Date(Date.now() + 900_000).toISOString()
            : null,
          attempts: attemptCreated
            ? [{ id: 'attempt-id', state: 'open', checkoutUrl: payLink }]
            : [],
        }
      case '/referrals/transfer-limits':
        return {
          minimumUsd: '1',
          maximumUsd: rewards,
          incrementUsd: '0.000002',
          canTransfer: true,
          revision: 7,
        }
      default:
        if (path.startsWith('/referrals/transfers/')) return { item: transfer }
        throw new Error(`Unexpected wallet request: ${path}`)
    }
  })
  vi.mocked(walletWrite).mockImplementation(async (path, body) => {
    if (path === `/orders/${orderId}/attempts`) {
      attemptCreated = true
      return { operationId: 'accepted' }
    }
    if (
      path === '/referrals/transfers' &&
      'transferId' in body &&
      typeof body.transferId === 'string'
    ) {
      transfer = { id: body.transferId, state: 'transferred' }
      return { operationId: 'accepted' }
    }
    throw new Error(`Unexpected wallet mutation: ${path}`)
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={client}>
        <ShtabiumWallet
          session={{
            enabled: true,
            configured: true,
            linked: true,
            connected,
          }}
          retryConnection={() => {}}
        />
      </QueryClientProvider>
    </I18nextProvider>
  )
}

it('does not ask the user to sign in again when wallet session delegation is unavailable', async () => {
  mountWallet({ connected: false })
  expect(
    await screen.findByText(
      'Your wallet is being connected. Try again in a moment.'
    )
  ).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'Sign in again' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByText(
      'Sign in to NewAPI with Shtabium again to open your wallet.'
    )
  ).not.toBeInTheDocument()
})

it('shows an ordinary recoverable error for the legacy wallet reconnect code', () => {
  render(
    <I18nextProvider i18n={i18n}>
      <WalletError code='wallet_reconnect' />
    </I18nextProvider>
  )
  expect(screen.getByRole('alert')).toHaveTextContent(
    'Unable to complete this action. Try again.'
  )
  expect(screen.queryByText('Sign in again')).not.toBeInTheDocument()
})

it('uses the country hint until the customer selects another method', async () => {
  mountWallet({ preferRub: true })
  const card = await screen.findByRole('radio', { name: /Card payment/ })
  expect(card).toHaveAttribute('aria-checked', 'true')
  fireEvent.click(screen.getByRole('radio', { name: /USDT/ }))
  await waitFor(() => expect(card).toHaveAttribute('aria-checked', 'false'))
})

it('quotes rubles, requires terms, retries the same order and links the issued invoice', async () => {
  let submittedOrder = false
  vi.mocked(walletOperation).mockImplementation(async (path) => {
    if (path === '/quotes') {
      return {
        quoteId,
        paymentCurrency: 'RUB',
        paymentAmount: '500.50',
        creditUsd: '6.25',
        bonusUsd: '0.50',
        expiresAt: '2099-01-01T00:00:00.000Z',
        tosRevision: 'wallet-terms-1',
      }
    }
    if (path === '/orders') {
      if (!submittedOrder) {
        submittedOrder = true
        throw new Error('wallet_core_unavailable')
      }
      return { orderId }
    }
    throw new Error(`Unexpected operation: ${path}`)
  })
  mountWallet()
  fireEvent.click(await screen.findByText(/Card payment/))
  await waitFor(() =>
    expect(screen.getByRole('textbox', { name: 'Amount' })).toBeVisible()
  )
  fireEvent.change(screen.getByRole('textbox', { name: 'Amount' }), {
    target: { value: '500,50' },
  })
  expect(await screen.findByText('Balance credit')).toBeVisible()
  expect(await screen.findByText('Includes $0.50 bonus')).toBeVisible()
  expect(walletOperation).toHaveBeenCalledWith(
    '/quotes',
    { method: 'rub', amountRub: '500.50' },
    expect.any(String)
  )
  const create = screen.getByRole('button', { name: 'Continue to payment' })
  expect(create).toBeDisabled()
  expect(screen.queryByText(/Terms valid until|Pay by/)).not.toBeInTheDocument()
  expect(
    vi.mocked(walletOperation).mock.calls.some(([path]) => path === '/orders')
  ).toBe(false)
  fireEvent.click(
    screen.getByRole('checkbox', { name: 'I accept the Shtabium top-up terms' })
  )
  fireEvent.click(create)
  expect(
    await screen.findByText('Unable to complete this action. Try again.')
  ).toBeVisible()
  const resume = screen.getByRole('button', { name: 'Resume payment' })
  await waitFor(() => expect(resume).toBeEnabled())
  fireEvent.click(resume)
  const checkout = await screen.findByRole('link', {
    name: 'Open payment page',
  })
  expect(checkout).toHaveAttribute('href', `${payLink}#shtabium-return=web`)
  expect(screen.getByText(/Pay by/)).toBeVisible()
  const orders = vi
    .mocked(walletOperation)
    .mock.calls.filter(([path]) => path === '/orders')
  expect(orders).toHaveLength(2)
  expect(orders[0]).toEqual(orders[1])
  expect(walletWrite).toHaveBeenCalledWith(
    `/orders/${orderId}/attempts`,
    { expectedRevision: 3 },
    expect.any(String)
  )
})

it('shows the normal crypto checkout and configured offers without exposing payment environment details', async () => {
  vi.mocked(walletOperation).mockResolvedValue({
    quoteId,
    paymentCurrency: 'USD',
    paymentAmount: '5',
    creditUsd: '5.50',
    bonusUsd: '0.50',
    expiresAt: '2099-01-01T00:00:00.000Z',
    tosRevision: 'wallet-terms-1',
  })
  mountWallet({ rub: false })
  expect(
    await screen.findByText('USDT · BNB Smart Chain (BEP-20)')
  ).toBeVisible()
  expect(screen.queryByText('Test checkout')).toBeNull()
  expect(screen.queryByText('Card payment')).toBeNull()
  const amountGroup = screen.getByRole('group', { name: 'Quick amounts' })
  expect(screen.getByRole('textbox', { name: 'Amount' })).toHaveValue('20')
  expect(
    within(amountGroup).getByRole('button', { name: /20 USDT paid/ })
  ).toHaveAttribute('aria-pressed', 'true')
  expect(
    within(amountGroup).getByRole('button', { name: /500 USDT paid/ })
  ).toHaveTextContent('$525+$25 bonus')
  fireEvent.click(
    within(amountGroup).getByRole('button', { name: /5 USDT paid/ })
  )
  await waitFor(() =>
    expect(walletOperation).toHaveBeenCalledWith(
      '/quotes',
      {
        method: 'crypto',
        amountUsd: '5',
      },
      expect.any(String)
    )
  )
  expect(
    await screen.findByDisplayValue(
      `${window.location.origin}/wallet?invite=abcdefghijklmnopqrstuvwxyz012345`
    )
  ).toBeVisible()
  expect(await screen.findByText('Includes $0.50 bonus')).toBeVisible()
})

it.each([true, false])(
  'checks the returned payment mode for a beta quote (returned beta: %s)',
  async (quotedBeta) => {
    vi.mocked(walletOperation).mockResolvedValue({
      quoteId,
      paymentCurrency: 'USD',
      paymentAmount: '5',
      creditUsd: '5.50',
      bonusUsd: '0.50',
      betaPayment: quotedBeta,
      expiresAt: '2099-01-01T00:00:00.000Z',
      tosRevision: 'wallet-terms-1',
    })
    mountWallet({ rub: false, beta: true })
    const amounts = await screen.findByRole('group', {
      name: 'Quick amounts',
    })
    fireEvent.click(
      within(amounts).getByRole('button', { name: /5 USDT paid/ })
    )
    if (quotedBeta) {
      expect(await screen.findByText('Includes $0.50 bonus')).toBeVisible()
    } else {
      expect(
        await screen.findByText('This payment method is currently unavailable.')
      ).toBeVisible()
      expect(
        screen.queryByRole('button', { name: 'Continue to payment' })
      ).toBeNull()
    }
    expect(walletOperation).toHaveBeenCalledWith(
      '/quotes',
      { method: 'crypto', amountUsd: '5', betaPayment: true },
      expect.any(String)
    )
  }
)

it('keeps the previous total while re-quoting, resets consent and ignores a late quote', async () => {
  let releaseEarlier: (() => void) | undefined
  vi.mocked(walletOperation).mockImplementation(async (path, body) => {
    if (path !== '/quotes' || !('amountUsd' in body)) {
      throw new Error(`Unexpected operation: ${path}`)
    }
    const amount = body.amountUsd
    const totals = {
      '20': { creditUsd: '20.4', bonusUsd: '0.4' },
      '5000': { creditUsd: '5300', bonusUsd: '300' },
      '500': { creditUsd: '525', bonusUsd: '25' },
    }
    const result = {
      quoteId,
      paymentCurrency: 'USD',
      paymentAmount: amount,
      ...totals[amount as keyof typeof totals],
      expiresAt: '2099-01-01T00:00:00.000Z',
      tosRevision: 'wallet-terms-1',
    }
    if (amount !== '5000') return result
    return new Promise((resolve) => {
      releaseEarlier = () => resolve(result)
    })
  })
  mountWallet({ rub: false })
  expect(await screen.findByText('20.40 USD')).toBeVisible()
  const input = screen.getByRole('textbox', { name: 'Amount' })
  fireEvent.click(
    screen.getByRole('checkbox', { name: 'I accept the Shtabium top-up terms' })
  )
  expect(
    screen.getByRole('button', { name: 'Continue to payment' })
  ).toBeEnabled()

  fireEvent.change(input, { target: { value: '5000' } })
  expect(screen.getByText('Previous quote')).toBeVisible()
  expect(screen.getByText('20.40 USD')).toBeVisible()
  expect(
    screen.getByRole('button', { name: 'Continue to payment' })
  ).toBeDisabled()
  await waitFor(() => expect(releaseEarlier).toBeDefined())
  fireEvent.change(input, { target: { value: '500' } })
  expect(await screen.findByText('525.00 USD')).toBeVisible()
  await act(async () => releaseEarlier?.())
  expect(screen.queryByText('5,300.00 USD')).toBeNull()
  expect(
    screen.getByRole('checkbox', { name: 'I accept the Shtabium top-up terms' })
  ).not.toBeChecked()

  fireEvent.click(screen.getByRole('button', { name: 'History' }))
  expect(await screen.findByText('No credits yet.')).toBeVisible()
  fireEvent.click(screen.getByRole('button', { name: 'Back' }))
  expect(screen.getByRole('textbox', { name: 'Amount' })).toHaveValue('500')
  expect(screen.getByText('525.00 USD')).toBeVisible()
  expect(
    vi.mocked(walletOperation).mock.calls.every(([path]) => path === '/quotes')
  ).toBe(true)
})

it('accepts only a hosted invoice under the Core checkout origin', () => {
  expect(checkoutLink(payLink, payOrigin)).toBe(
    `${payLink}#shtabium-return=web`
  )
  for (const invalid of [
    payLink.replace('pay.example.test', 'pay.example.test.attacker.test'),
    payLink.replace('https:', 'http:'),
    payLink.replace('/pay/', '/redirect/'),
    `${payLink}?redirect=https://attacker.test`,
  ]) {
    expect(checkoutLink(invalid, payOrigin)).toBeNull()
  }
})

it('starts a fresh wallet read after the previous view aborts its request', async () => {
  const { walletRead: read } =
    await vi.importActual<typeof import('../shtabium-api')>('../shtabium-api')
  const previousAdapter = api.defaults.adapter
  let start: (() => void) | undefined
  let release: (() => void) | undefined
  const started = new Promise<void>((resolve) => {
    start = resolve
  })
  const finish = new Promise<void>((resolve) => {
    release = resolve
  })
  const previous = new AbortController()
  api.defaults.adapter = async (config) => {
    if (config.signal === previous.signal) {
      start?.()
      await finish
    }
    return {
      data: { enabled: true },
      status: 200,
      statusText: 'OK',
      headers: {},
      config,
    }
  }

  try {
    const cancelled = read('/policy', previous.signal).catch(
      (error: unknown) => error
    )
    await started
    previous.abort()
    const current = read('/policy', new AbortController().signal)
    release?.()
    expect(await cancelled).toMatchObject({ code: 'ERR_CANCELED' })
    await expect(current).resolves.toEqual({ enabled: true })
  } finally {
    api.defaults.adapter = previousAdapter
  }
})

it('submits the exact referral transfer amount and displays the owned receipt', async () => {
  mountWallet({ rewards: '3.750002' })
  expect(await screen.findByText('Served referral terms: 22.5%.')).toBeVisible()
  const openTransfer = await screen.findByRole('button', {
    name: 'Transfer to Balance',
  })
  await waitFor(() => expect(openTransfer).toBeEnabled())
  fireEvent.click(openTransfer)
  const form = within(await screen.findByRole('dialog'))
  fireEvent.click(form.getByRole('button', { name: 'Max' }))
  expect(form.getByLabelText('Amount · USD')).toHaveValue('3.750002')
  fireEvent.click(form.getByRole('button', { name: 'Transfer' }))
  expect(await screen.findByText('Credited')).toBeVisible()
  const call = vi
    .mocked(walletWrite)
    .mock.calls.find(([path]) => path === '/referrals/transfers')
  expect(call).toEqual([
    '/referrals/transfers',
    {
      transferId: call?.[2],
      amountUsd: '3.750002',
      expectedRevision: 7,
    },
    expect.any(String),
  ])
})

it.each(['en', 'zhCN', 'zhTW', 'ru', 'fr', 'ja', 'vi', 'invalid'])(
  'displays quoted fiat in its actual currency and preserves the exact decimal amount in %s',
  (language) => {
    const locale = toIntlLocale(language)
    const amount = formatPaymentCurrencyAmount(
      '0.000000000000000001',
      'USD',
      locale
    )
    expect(amount).toContain('USD')
    expect(amount).toMatch(/000000000000000001/)
    expect(formatPaymentCurrencyAmount('500.50', 'RUB', locale)).toContain(
      'RUB'
    )
  }
)
