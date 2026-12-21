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
import {
  keepPreviousData,
  useInfiniteQuery,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import { ArrowLeft, ArrowUpRight, History, Loader2 } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import { Button, buttonVariants } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { toIntlLocale } from '@/i18n/languages'

import '@/styles/wallet-top-up.css'

import { formatTopUpAmount, normalizeTopUpAmount } from './lib/format'
import {
  checkoutLink,
  walletErrorCode,
  walletOperation,
  walletRead,
  walletWrite,
  type CheckoutPolicy,
  type PaymentMethod,
  type WalletCredit,
  type WalletOrder,
  type WalletOrderCandidate,
} from './shtabium-api'
import {
  OrderCandidates,
  OrderStatus,
  TopUpAmount,
  TopUpHistory,
  TopUpTotals,
} from './shtabium-top-up-view'
import { WalletError } from './shtabium-wallet-ui'

const decimal = z.string().regex(/^(0|[1-9]\d{0,19})(\.\d{1,18})?$/)
const quoteSchema = z.object({
  quoteId: z.uuid(),
  paymentCurrency: z.enum(['USD', 'RUB']),
  betaPayment: z.boolean().optional(),
  paymentAmount: decimal,
  creditUsd: decimal,
  bonusUsd: decimal.optional(),
  expiresAt: z.string(),
  tosRevision: z.string(),
})

const draftSchema = z.object({
  method: z.enum(['crypto', 'rub']),
  amount: z.string(),
  beta: z.boolean(),
  quoteKey: z.uuid(),
  orderKey: z.uuid(),
  attemptKey: z.uuid(),
  quote: quoteSchema.optional(),
  orderID: z.uuid().optional(),
  orderRequested: z.boolean().optional(),
  orderRevision: z.number().int().positive().optional(),
  attempted: z.boolean().optional(),
})

type Draft = z.infer<typeof draftSchema>
type QuoteRequest = Pick<Draft, 'amount' | 'method' | 'beta' | 'quoteKey'> & {
  tosRevision: string
}
type Page<T> = { items: T[]; nextCursor?: string | null }

function loadDraft(storageKey: string): Draft | null {
  try {
    return draftSchema.parse(
      JSON.parse(sessionStorage.getItem(storageKey) ?? 'null')
    )
  } catch {
    return null
  }
}

// Local country hint only. Never restrict payment methods by time zone.
const russianZones = new Set([
  'Europe/Kaliningrad',
  'Europe/Moscow',
  'Europe/Kirov',
  'Europe/Volgograd',
  'Europe/Astrakhan',
  'Europe/Saratov',
  'Europe/Ulyanovsk',
  'Europe/Samara',
  'Asia/Yekaterinburg',
  'Asia/Omsk',
  'Asia/Novosibirsk',
  'Asia/Barnaul',
  'Asia/Tomsk',
  'Asia/Novokuznetsk',
  'Asia/Krasnoyarsk',
  'Asia/Irkutsk',
  'Asia/Chita',
  'Asia/Yakutsk',
  'Asia/Khandyga',
  'Asia/Vladivostok',
  'Asia/Ust-Nera',
  'Asia/Magadan',
  'Asia/Sakhalin',
  'Asia/Srednekolymsk',
  'Asia/Kamchatka',
  'Asia/Anadyr',
])
function preferRub() {
  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone
  return russianZones.has(zone)
}
function isClosed(state?: string) {
  return state === 'credited' || state === 'cancelled' || state === 'expired'
}

function decimalAtoms(value: string) {
  const [whole, fraction = ''] = value.split('.')
  return BigInt(whole) * 10n ** 18n + BigInt(fraction.padEnd(18, '0'))
}

function canonicalAmount(
  input: string,
  method: PaymentMethod,
  policy?: CheckoutPolicy
) {
  const value = normalizeTopUpAmount(input)
  if (!value) return ''
  const amount = decimalAtoms(value)
  if (
    method === 'crypto' &&
    ((policy?.minPaidUsd && amount < decimalAtoms(policy.minPaidUsd)) ||
      (policy?.maxPaidUsd && amount > decimalAtoms(policy.maxPaidUsd)))
  ) {
    return ''
  }
  // Preserve the decimal the customer reviewed. Core owns financial validation.
  return value
}

export function ShtabiumTopUp(props: {
  sid: string
  initialShowHistory?: boolean
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage ?? i18n.language) ?? 'en'
  const client = useQueryClient()
  const prefix = ['shtabium-wallet', props.sid] as const
  const storageKey = `newapi:shtabium-wallet:${props.sid}:checkout`
  const [draft, setDraft] = useState(() => loadDraft(storageKey))
  const [selection, setSelection] = useState<PaymentMethod | undefined>(
    draft?.method
  )
  const [editedAmount, setEditedAmount] = useState<string | null>(
    draft?.amount ?? null
  )
  const [consentedQuote, setConsentedQuote] = useState<string>()
  const [showHistory, setShowHistory] = useState(
    props.initialShowHistory ?? false
  )
  const [selected, setSelected] = useState<string>()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()
  const [quoteRequest, setQuoteRequest] = useState<QuoteRequest>()
  const [expiredQuote, setExpiredQuote] = useState<string>()
  const activeMutation = useRef(false)

  const policy = useQuery({
    queryKey: [...prefix, 'policy'],
    queryFn: ({ signal }) => walletRead<CheckoutPolicy>('/policy', signal),
    retry: false,
    meta: { errorToast: false },
  })
  const methods = policy.data
  const rub = methods?.rubEnabled === true
  const crypto = methods?.enabled === true
  const method =
    ((selection ? selection === 'rub' : (methods?.preferRub ?? preferRub())) &&
      rub) ||
    (!crypto && rub)
      ? 'rub'
      : 'crypto'
  const beta = method === 'crypto' && methods?.betaPaymentEnabled === true
  const configuredDefault = canonicalAmount('20', method, methods)
    ? '20'
    : (methods?.amountOptions?.[0]?.amountUsd ?? '')
  const amount = editedAmount ?? (method === 'crypto' ? configuredDefault : '')
  const validAmount = canonicalAmount(amount, method, methods)
  const tosRevision = methods?.tosRevision ?? ''
  const orderID = draft?.orderID ?? selected
  const order = useQuery({
    queryKey: [...prefix, 'order', orderID],
    queryFn: ({ signal }) =>
      walletRead<WalletOrder>(`/orders/${orderID}`, signal),
    enabled: orderID != null,
    refetchInterval: (query) =>
      isClosed(query.state.data?.state) ||
      (query.state.error && walletErrorCode(query.state.error) === 'not_found')
        ? false
        : 4_000,
    retry: false,
    meta: { errorToast: false },
  })
  const orders = useQuery({
    queryKey: [...prefix, 'orders'],
    queryFn: ({ signal }) =>
      walletRead<Page<WalletOrderCandidate>>('/orders?limit=20', signal),
    retry: false,
    meta: { errorToast: false },
  })
  const credits = useInfiniteQuery({
    queryKey: [...prefix, 'credits'],
    queryFn: ({ signal, pageParam }) =>
      walletRead<Page<WalletCredit>>(
        `/credits?limit=20${pageParam ? `&cursor=${encodeURIComponent(pageParam)}` : ''}`,
        signal
      ),
    initialPageParam: '',
    getNextPageParam: (page) => page.nextCursor ?? undefined,
    enabled: showHistory,
    retry: false,
    meta: { errorToast: false },
  })
  const current = order.data
  const closed = isClosed(current?.state)
  const candidates =
    orders.data?.items.filter((item) => !isClosed(item.state)) ?? []
  const orderRequested = draft?.orderRequested === true
  const canDraft =
    !orderID &&
    !orderRequested &&
    orders.isSuccess &&
    !candidates.length &&
    (crypto || rub)
  const canQuote = canDraft && !showHistory && !!validAmount && !!tosRevision
  const matches =
    quoteRequest?.amount === validAmount &&
    quoteRequest.method === method &&
    quoteRequest.beta === beta &&
    quoteRequest.tosRevision === tosRevision

  useEffect(() => {
    if (!canQuote || matches) return
    const timer = window.setTimeout(() => {
      setQuoteRequest({
        amount: validAmount,
        method,
        beta,
        tosRevision,
        quoteKey: cryptoUUID(),
      })
    }, 500)
    return () => window.clearTimeout(timer)
  }, [canQuote, matches, validAmount, method, beta, tosRevision])

  const reviewed = useQuery({
    queryKey: [...prefix, 'quote', quoteRequest?.quoteKey],
    queryFn: async () => {
      const request = quoteRequest
      if (!request) throw new Error('wallet_core_unavailable')
      const result = quoteSchema.parse(
        await walletOperation(
          '/quotes',
          request.method === 'rub'
            ? { method: 'rub', amountRub: request.amount }
            : {
                method: 'crypto',
                amountUsd: request.amount,
                ...(request.beta ? { betaPayment: true } : {}),
              },
          request.quoteKey
        )
      )
      if (
        (result.betaPayment === true) !== request.beta ||
        result.paymentCurrency !== (request.method === 'rub' ? 'RUB' : 'USD') ||
        decimalAtoms(result.paymentAmount) !== decimalAtoms(request.amount)
      ) {
        throw new Error('payment_method_unavailable')
      }
      return result
    },
    enabled: canQuote && matches,
    placeholderData: keepPreviousData,
    staleTime: Infinity,
    retry: false,
    meta: { errorToast: false },
  })
  const activeQuote =
    matches && !reviewed.isPlaceholderData ? reviewed.data : undefined
  const quote =
    activeQuote?.tosRevision === tosRevision &&
    activeQuote.quoteId !== expiredQuote &&
    Date.parse(activeQuote.expiresAt) > Date.now()
      ? activeQuote
      : undefined
  const previousQuote = validAmount && !quote ? reviewed.data : undefined
  const safeTermsUrl = methods?.tosUrl?.startsWith('https://')
    ? methods.tosUrl
    : null
  const quoteError = matches ? reviewed.error : null

  useEffect(() => {
    if (!activeQuote) return
    const remaining = Date.parse(activeQuote.expiresAt) - Date.now()
    if (remaining <= 0 || remaining > 2_147_483_647) return
    const timer = window.setTimeout(
      () => setExpiredQuote(activeQuote.quoteId),
      remaining
    )
    return () => window.clearTimeout(timer)
  }, [activeQuote])

  useEffect(() => {
    if (current?.state !== 'credited') return
    void client.invalidateQueries({
      queryKey: ['shtabium-wallet', props.sid, 'balance'],
    })
    void client.invalidateQueries({
      queryKey: ['shtabium-wallet', props.sid, 'orders'],
    })
    void client.invalidateQueries({
      queryKey: ['shtabium-wallet', props.sid, 'credits'],
    })
  }, [client, props.sid, current?.state])

  const save = (next: Draft) => {
    try {
      sessionStorage.setItem(storageKey, JSON.stringify(next))
    } catch {
      throw new Error('wallet_storage_unavailable')
    }
    setDraft(next)
  }

  const act = async (operation: () => Promise<void>) => {
    if (activeMutation.current) return
    activeMutation.current = true
    setBusy(true)
    setError(undefined)
    try {
      await operation()
    } catch (err) {
      setError(walletErrorCode(err))
    } finally {
      activeMutation.current = false
      setBusy(false)
    }
  }

  const requestAttempt = async (next: Draft, currentOrder: WalletOrder) => {
    const pinned = {
      ...next,
      orderRevision: next.orderRevision ?? currentOrder.revision,
    }
    save(pinned)
    await walletWrite(
      `/orders/${currentOrder.id}/attempts`,
      { expectedRevision: pinned.orderRevision },
      pinned.attemptKey
    )
    save({ ...pinned, attempted: true })
    await client.invalidateQueries({
      queryKey: [...prefix, 'order', currentOrder.id],
    })
    await client.invalidateQueries({ queryKey: [...prefix, 'orders'] })
  }

  const confirm = () =>
    act(async () => {
      let next = orderRequested ? draft : null
      if (!next) {
        if (
          !canDraft ||
          !quote ||
          !quoteRequest ||
          !safeTermsUrl ||
          consentedQuote !== quote.quoteId ||
          !(Date.parse(quote.expiresAt) > Date.now())
        ) {
          throw new Error('quote_expired')
        }
        next = {
          ...quoteRequest,
          quote,
          orderKey: cryptoUUID(),
          attemptKey: cryptoUUID(),
          orderRequested: true,
        }
      }
      const reviewedQuote = next.quote
      if (!reviewedQuote) throw new Error('quote_expired')
      save(next)
      let result: { orderId: string }
      try {
        result = await walletOperation(
          '/orders',
          {
            quoteId: reviewedQuote.quoteId,
            tosRevision: reviewedQuote.tosRevision,
          },
          next.orderKey
        )
      } catch (err) {
        if (walletErrorCode(err) === 'quote_expired') {
          save({ ...next, orderRequested: false })
          setConsentedQuote(undefined)
          setQuoteRequest(undefined)
        }
        throw err
      }
      const id = z.uuid().parse(result.orderId)
      next = { ...next, orderID: id }
      save(next)
      const existing = await walletRead<WalletOrder>(`/orders/${id}`)
      if (existing.attempts.length === 0 && !isClosed(existing.state)) {
        await requestAttempt(next, existing)
      }
    })

  const resume = () =>
    act(async () => {
      if (
        !current ||
        current.state !== 'awaiting_payment' ||
        current.attempts.length !== 0
      ) {
        return
      }
      await requestAttempt(
        draft?.orderID === current.id
          ? draft
          : {
              method: current.paymentCurrency === 'RUB' ? 'rub' : 'crypto',
              amount: current.paymentAmount,
              beta: false,
              orderID: current.id,
              quoteKey: cryptoUUID(),
              orderKey: cryptoUUID(),
              attemptKey: cryptoUUID(),
            },
        current
      )
    })

  const startNew = () => {
    setSelected(undefined)
    setDraft(null)
    setEditedAmount(null)
    setConsentedQuote(undefined)
    setQuoteRequest(undefined)
    setError(undefined)
    try {
      sessionStorage.removeItem(storageKey)
    } catch {
      // A new order still requires storage before submission.
    }
    void orders.refetch()
  }

  const editAmount = (value: string) => {
    setEditedAmount(value)
    setConsentedQuote(undefined)
    setError(undefined)
  }

  const orderCheckout = checkoutLink(
    current?.invoiceExpiresAt &&
      Date.parse(current.invoiceExpiresAt) <= Date.now()
      ? null
      : current?.attempts[0]?.checkoutUrl,
    methods?.checkoutOrigin ?? null
  )
  const orderError = order.error ? walletErrorCode(order.error) : undefined
  const serviceError =
    error ??
    (showHistory
      ? credits.error && walletErrorCode(credits.error)
      : (orderError ??
        [policy.error, orders.error, quoteError]
          .filter(Boolean)
          .map(walletErrorCode)[0]))
  const cryptoUnit = beta ? 'USD' : 'USDT'
  const payableUnit = method === 'rub' ? 'RUB' : cryptoUnit
  const shownQuote = quote ?? previousQuote
  const savedQuote = orderRequested ? draft?.quote : undefined
  const orderUnit =
    current?.paymentCurrency === 'USD' &&
    draft?.orderID === current.id &&
    draft?.quote &&
    !draft.beta
      ? 'USDT'
      : (current?.paymentCurrency ?? 'USD')
  let quoteNote = ' '
  if (!quote && activeQuote) {
    quoteNote = t('Payment terms have expired')
  } else if (!quote && validAmount && !quoteError) {
    quoteNote = t('Calculating credit and bonus…')
  }
  const invoiceReady = current?.state === 'awaiting_payment' && orderCheckout
  const needsAttempt =
    current?.state === 'awaiting_payment' &&
    current.attempts.length === 0 &&
    !(draft?.orderID === current.id && draft.attempted)

  return (
    <section
      id='wallet-add-funds'
      className='wallet-top-up'
      aria-labelledby='wallet-top-up-title'
    >
      <header className='wallet-top-up-header'>
        <h2 id='wallet-top-up-title'>
          {showHistory ? t('Top-up history') : t('Top up')}
        </h2>
        <Button
          size='sm'
          variant='ghost'
          onClick={() => setShowHistory(!showHistory)}
        >
          {showHistory ? <ArrowLeft /> : <History />}
          {showHistory ? t('Back') : t('History')}
        </Button>
      </header>

      {serviceError && <WalletError code={serviceError} />}
      {showHistory ? (
        <TopUpHistory
          items={credits.data?.pages.flatMap((page) => page.items)}
          locale={locale}
          pending={credits.isPending}
          retry={credits.isError ? () => void credits.refetch() : undefined}
          loadMore={
            credits.hasNextPage ? () => void credits.fetchNextPage() : undefined
          }
          loadingMore={credits.isFetchingNextPage}
        />
      ) : (
        <>
          {(policy.isError || orders.isError) && (
            <Button
              variant='outline'
              onClick={() => {
                void policy.refetch()
                void orders.refetch()
              }}
            >
              {t('Retry')}
            </Button>
          )}
          {((orderID && order.isPending) ||
            (!orderID &&
              !orderRequested &&
              (policy.isPending || orders.isPending))) && (
            <Skeleton className='h-32 rounded-2xl' />
          )}
          {canDraft && methods && (
            <>
              <TopUpAmount
                amount={amount}
                validAmount={validAmount}
                locale={locale}
                method={method}
                crypto={crypto}
                rub={rub}
                policy={methods}
                onAmount={editAmount}
                onMethod={(next) => {
                  setSelection(next)
                  setQuoteRequest(undefined)
                  editAmount(next === 'crypto' ? configuredDefault : '')
                }}
              />
              <TopUpTotals
                payable={
                  validAmount
                    ? formatTopUpAmount(
                        quote?.paymentAmount ?? validAmount,
                        payableUnit,
                        locale
                      )
                    : '—'
                }
                credit={shownQuote?.creditUsd}
                bonus={shownQuote?.bonusUsd}
                previous={!!previousQuote}
                locale={locale}
                keepBonusSpace
              />
              <p className='wallet-top-up-note' role='status'>
                {quoteNote}
              </p>
              <div className='wallet-top-up-consent'>
                {quote && safeTermsUrl && (
                  <>
                    <Checkbox
                      id='shtabium-wallet-terms'
                      aria-labelledby='shtabium-wallet-terms-label'
                      checked={consentedQuote === quote.quoteId}
                      onCheckedChange={(checked) =>
                        setConsentedQuote(checked ? quote.quoteId : undefined)
                      }
                    />
                    <span
                      id='shtabium-wallet-terms-label'
                      className='wallet-top-up-terms'
                    >
                      <Label htmlFor='shtabium-wallet-terms'>
                        {t('I accept the')}
                      </Label>{' '}
                      <a href={safeTermsUrl} target='_blank' rel='noreferrer'>
                        {t('Shtabium top-up terms')}
                      </a>
                    </span>
                  </>
                )}
              </div>
              <footer className='wallet-top-up-actions'>
                {quoteError || (activeQuote && !quote) ? (
                  <Button
                    onClick={() => {
                      setConsentedQuote(undefined)
                      setQuoteRequest({
                        amount: validAmount,
                        method,
                        beta,
                        tosRevision,
                        quoteKey: cryptoUUID(),
                      })
                    }}
                  >
                    {t('Refresh terms')}
                  </Button>
                ) : (
                  <Button
                    onClick={confirm}
                    disabled={
                      !quote ||
                      !safeTermsUrl ||
                      consentedQuote !== quote.quoteId ||
                      busy
                    }
                  >
                    {t('Continue to payment')}
                  </Button>
                )}
              </footer>
            </>
          )}
          {!orderID &&
            !orderRequested &&
            orders.isSuccess &&
            candidates.length > 0 && (
              <OrderCandidates
                items={candidates}
                locale={locale}
                onSelect={(id) => {
                  setSelected(id)
                  setError(undefined)
                }}
              />
            )}
          {!orderID &&
            !orderRequested &&
            methods &&
            !crypto &&
            !rub &&
            !candidates.length && (
              <p className='wallet-top-up-note'>
                {t('Shtabium payments are currently unavailable.')}
              </p>
            )}
          {!orderID && savedQuote && (
            <>
              <OrderStatus state='creating' />
              <TopUpTotals
                payable={formatTopUpAmount(
                  savedQuote.paymentAmount,
                  savedQuote.paymentCurrency === 'USD' &&
                    !savedQuote.betaPayment
                    ? 'USDT'
                    : savedQuote.paymentCurrency,
                  locale
                )}
                credit={savedQuote.creditUsd}
                bonus={savedQuote.bonusUsd}
                locale={locale}
              />
              <footer className='wallet-top-up-actions'>
                <Button onClick={confirm} disabled={busy}>
                  {busy && (
                    <Loader2 className='animate-spin motion-reduce:animate-none' />
                  )}
                  {t('Resume payment')}
                </Button>
              </footer>
            </>
          )}
          {current && (
            <div className='wallet-top-up-status'>
              <OrderStatus
                state={
                  order.isError
                    ? 'connection_error'
                    : current.state === 'invoice_pending' &&
                        current.attempts[0]?.state === 'unknown'
                      ? 'unknown'
                      : current.state === 'awaiting_payment' &&
                          current.attempts.length &&
                          !invoiceReady
                        ? 'unknown'
                        : current.state
                }
                ready={!!invoiceReady}
              />
              {invoiceReady && current.invoiceExpiresAt && (
                <p className='wallet-top-up-note'>
                  {t('Pay by {{time}}', {
                    time: new Intl.DateTimeFormat(locale, {
                      dateStyle: 'medium',
                      timeStyle: 'short',
                    }).format(new Date(current.invoiceExpiresAt)),
                  })}
                </p>
              )}
              <TopUpTotals
                payable={formatTopUpAmount(
                  current.paymentAmount,
                  orderUnit,
                  locale
                )}
                credit={current.creditUsd}
                bonus={
                  draft?.orderID === current.id
                    ? draft?.quote?.bonusUsd
                    : undefined
                }
                locale={locale}
              />
              <footer className='wallet-top-up-actions'>
                {!closed && !needsAttempt && (
                  <Button
                    variant={invoiceReady ? 'ghost' : 'default'}
                    disabled={busy || order.isFetching}
                    onClick={() => {
                      setError(undefined)
                      void order.refetch()
                    }}
                  >
                    {t('Check status')}
                  </Button>
                )}
                {invoiceReady && (
                  <a
                    href={orderCheckout}
                    target='_blank'
                    rel='noreferrer'
                    className={buttonVariants()}
                  >
                    {t('Open payment page')} <ArrowUpRight />
                  </a>
                )}
                {needsAttempt && (
                  <Button onClick={resume} disabled={busy}>
                    {t('Resume payment')}
                  </Button>
                )}
                {closed && (
                  <Button onClick={startNew} disabled={busy}>
                    {t('New top-up')}
                  </Button>
                )}
              </footer>
            </div>
          )}
          {orderID && order.isError && !current && (
            <footer className='wallet-top-up-actions'>
              <Button
                onClick={
                  orderError === 'not_found'
                    ? startNew
                    : () => void order.refetch()
                }
              >
                {orderError === 'not_found'
                  ? t('New top-up')
                  : t('Check status')}
              </Button>
            </footer>
          )}
        </>
      )}
    </section>
  )
}

function cryptoUUID() {
  return globalThis.crypto.randomUUID()
}
