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
  Check,
  CircleAlert,
  Clock3,
  ExternalLink,
  RotateCcw,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { Skeleton } from '@/components/ui/skeleton'
import { formatPaymentCurrencyAmount } from '@/lib/currency'

import { formatTopUpAmount, normalizeTopUpAmount } from './lib/format'
import type {
  CheckoutPolicy,
  PaymentMethod,
  WalletCredit,
  WalletOrderCandidate,
} from './shtabium-api'
import { WalletOrderState } from './shtabium-wallet-ui'

function hasBonus(bonus?: string): bonus is string {
  return !!bonus && /[1-9]/.test(bonus)
}

export function TopUpAmount(props: {
  amount: string
  validAmount: string
  method: PaymentMethod
  locale: string
  crypto: boolean
  rub: boolean
  policy: CheckoutPolicy
  onAmount: (value: string) => void
  onMethod: (value: PaymentMethod) => void
}) {
  const { t, i18n } = useTranslation()
  const ru = i18n?.language?.startsWith('ru')
  const rubles = props.method === 'rub'
  const unit = rubles ? 'RUB' : 'USDT'
  const options = rubles
    ? (props.policy.rubAmountOptions ?? []).map(({ amountRub }) => ({
        amount: amountRub,
        credit: undefined,
        bonus: undefined,
      }))
    : (props.policy.amountOptions ?? []).map(
        ({ amountUsd, creditUsd, bonusUsd }) => ({
          amount: amountUsd,
          credit: creditUsd,
          bonus: bonusUsd,
        })
      )
  const invalid = !!props.amount && !props.validAmount
  let presetsLabel = t('Pay → Balance credit')
  if (rubles) presetsLabel = t('Quick amounts')
  if (options.some((option) => hasBonus(option.bonus))) {
    presetsLabel = t('Pay → Balance with bonus included')
  }
  return (
    <div className='wallet-top-up-amounts'>
      {props.crypto && props.rub ? (
        <RadioGroup
          value={props.method}
          onValueChange={(value) => {
            if (value === 'crypto' || value === 'rub') props.onMethod(value)
          }}
          aria-label={t('Payment Method')}
          className='wallet-top-up-methods'
        >
          <label>
            <RadioGroupItem value='crypto' /> USDT · BNB Smart Chain (BEP-20){' '}
            {ru ? '· для зарубежья' : '· international'}
          </label>
          <label>
            <RadioGroupItem value='rub' />{' '}
            {ru
              ? 'Карта или СБП · ₽ · для России'
              : 'Card payment / SBP · RUB · Russia'}
          </label>
        </RadioGroup>
      ) : (
        <p className='wallet-top-up-method'>
          {rubles
            ? `${ru ? 'Карта или СБП · ₽ · для России' : 'Card payment / SBP · RUB · Russia'}`
            : 'USDT · BNB Smart Chain (BEP-20)'}
        </p>
      )}
      <label className='wallet-top-up-input'>
        <span>{t('Amount')}</span>
        <Input
          inputMode='decimal'
          autoComplete='off'
          spellCheck={false}
          maxLength={24}
          value={props.amount}
          aria-invalid={invalid}
          aria-describedby={invalid ? 'shtabium-amount-error' : undefined}
          onChange={(event) =>
            props.onAmount(event.target.value.replace(',', '.'))
          }
        />
        <span aria-hidden='true'>{unit}</span>
      </label>
      {invalid && (
        <p
          id='shtabium-amount-error'
          className='wallet-top-up-note wallet-top-up-invalid'
        >
          {!rubles &&
          normalizeTopUpAmount(props.amount) &&
          props.policy.minPaidUsd &&
          props.policy.maxPaidUsd
            ? t('Enter an amount between {{minimum}} and {{maximum}}', {
                minimum: formatTopUpAmount(
                  props.policy.minPaidUsd,
                  unit,
                  props.locale,
                  true
                ),
                maximum: formatTopUpAmount(
                  props.policy.maxPaidUsd,
                  unit,
                  props.locale,
                  true
                ),
              })
            : t('Enter a positive amount with up to two decimal places.')}
        </p>
      )}
      {options.length > 0 && (
        <div className='wallet-top-up-presets'>
          <p>{presetsLabel}</p>
          <div
            role='group'
            aria-label={t('Quick amounts')}
            className='wallet-top-up-preset-grid'
          >
            {options.map(({ amount, credit, bonus }) => {
              const paid = formatTopUpAmount(amount, unit, props.locale, true)
              const balance = credit
                ? formatTopUpAmount(credit, '$', props.locale, true)
                : undefined
              const bonusLabel = hasBonus(bonus)
                ? formatTopUpAmount(bonus, '$', props.locale, true)
                : undefined
              let label = paid
              if (balance && bonusLabel) {
                label = t(
                  '{{amount}} paid, {{credit}} to balance, including {{bonus}} bonus',
                  {
                    amount: paid,
                    credit: balance,
                    bonus: bonusLabel,
                  }
                )
              } else if (balance) {
                label = t('{{amount}} paid, {{credit}} to balance', {
                  amount: paid,
                  credit: balance,
                })
              }
              return (
                <Button
                  key={amount}
                  variant='ghost'
                  className='wallet-top-up-preset'
                  aria-pressed={
                    props.validAmount !== '' &&
                    formatTopUpAmount(
                      props.validAmount,
                      unit,
                      props.locale,
                      true
                    ) === paid
                  }
                  aria-label={label}
                  onClick={() => props.onAmount(amount.replace(/\.00$/, ''))}
                >
                  {balance ? (
                    <span className='wallet-top-up-preset-values'>
                      <span>{paid}</span>
                      <span aria-hidden='true'>→</span>
                      <strong>{balance}</strong>
                    </span>
                  ) : (
                    <strong>{paid}</strong>
                  )}
                  {bonusLabel && (
                    <small className='wallet-top-up-badge'>
                      {t('+{{bonus}} bonus', { bonus: bonusLabel })}
                    </small>
                  )}
                </Button>
              )
            })}
          </div>
        </div>
      )}
    </div>
  )
}

export function TopUpTotals(props: {
  payable: string
  credit?: string
  bonus?: string
  previous?: boolean
  keepBonusSpace?: boolean
  locale: string
}) {
  const { t } = useTranslation()
  const bonus = hasBonus(props.bonus)
    ? formatTopUpAmount(props.bonus, '$', props.locale, true)
    : undefined
  return (
    <dl className='wallet-top-up-totals'>
      <div>
        <dt>{t('Payment amount')}</dt>
        <dd key={props.payable}>{props.payable}</dd>
      </div>
      <div data-previous={props.previous || undefined}>
        <dt>{props.previous ? t('Previous quote') : t('Balance credit')}</dt>
        <dd key={props.credit}>
          {props.credit
            ? formatTopUpAmount(props.credit, 'USD', props.locale)
            : '—'}
        </dd>
        {(props.keepBonusSpace || bonus) && (
          <p
            className='wallet-top-up-bonus'
            data-empty={!bonus}
            aria-hidden={!bonus}
          >
            {bonus ? t('Includes {{bonus}} bonus', { bonus }) : '\u00a0'}
          </p>
        )}
      </div>
    </dl>
  )
}

function PaymentProgress(props: { step: number; completed?: boolean }) {
  const { t } = useTranslation()
  return (
    <ol className='wallet-top-up-progress' aria-label={t('Payment progress')}>
      {[t('Review'), t('Payment'), t('Balance')].map((label, index) => (
        <li
          key={label}
          aria-current={props.step === index ? 'step' : undefined}
        >
          <span
            aria-hidden='true'
            data-complete={index < props.step || props.completed}
          >
            {index < props.step || props.completed ? <Check /> : index + 1}
          </span>
          {label}
        </li>
      ))}
    </ol>
  )
}

export function OrderStatus(props: { state: string; ready?: boolean }) {
  const { t } = useTranslation()
  const waiting = {
    heading: t('Waiting for payment link…'),
    detail: t(
      'The payment service is preparing your invoice. This page checks the order automatically.'
    ),
    icon: <Clock3 />,
    step: 1,
  }
  const ended = {
    detail: t(
      'If you already sent funds, contact support before starting another top-up.'
    ),
    icon: <CircleAlert />,
    step: 1,
    tone: 'warning',
  }
  const russian = useTranslation().i18n?.language?.startsWith('ru')
  const states = {
    connection_error: {
      ...waiting,
      heading: russian ? 'Не удалось обновить заказ' : 'Order update failed',
      detail: russian
        ? 'Проверьте связь и обновите статус исходного заказа.'
        : 'Check your connection and refresh the original order.',
    },
    unknown: {
      ...waiting,
      heading: russian
        ? 'Проверяем исходный счёт'
        : 'Checking the original invoice',
      detail: russian
        ? 'Ссылка пока недоступна. Проверьте статус, не оплачивайте повторно.'
        : 'The link is unavailable. Check status and avoid paying twice.',
    },

    creating: {
      heading: t('Preparing your top-up…'),
      detail: t(
        'We’ll check the original payment first. Don’t pay again while its status is unknown.'
      ),
      icon: <Clock3 />,
      step: 0,
    },
    ready: {
      heading: t('Ready to pay'),
      detail: t(
        'The payment page shows the exact amount and network. We’ll check the result here automatically.'
      ),
      icon: <ExternalLink />,
      step: 1,
    },
    credit_pending: {
      heading: t('Payment received. Updating your balance…'),
      detail: t(
        'Your payment is confirmed. We’re waiting for the credit; no further payment is needed.'
      ),
      icon: <Check />,
      step: 2,
      tone: 'success',
    },
    credited: {
      heading: t('Your balance has been topped up'),
      detail: t('The credit is confirmed.'),
      icon: <Check />,
      step: 2,
      tone: 'success',
    },
    needs_review: {
      heading: t('We need to check this payment'),
      detail: t(
        'Contact support about this payment. Keep the original order; don’t pay again.'
      ),
      icon: <CircleAlert />,
      step: 2,
      tone: 'warning',
    },
    expired: { ...ended, heading: t('Expired') },
    cancelled: { ...ended, heading: t('Cancelled') },
  }
  const lookup = props.ready ? 'ready' : props.state
  const state = Object.hasOwn(states, lookup)
    ? states[lookup as keyof typeof states]
    : waiting
  const tone = 'tone' in state ? state.tone : undefined
  return (
    <>
      <PaymentProgress step={state.step} completed={lookup === 'credited'} />
      <div className='wallet-top-up-status-card' role='status' data-tone={tone}>
        <span className='wallet-top-up-status-icon' aria-hidden='true'>
          {state.icon}
        </span>
        <div>
          <h3>{state.heading}</h3>
          <p>{state.detail}</p>
        </div>
      </div>
    </>
  )
}

export function OrderCandidates(props: {
  items: WalletOrderCandidate[]
  locale: string
  onSelect: (id: string) => void
}) {
  const { t } = useTranslation()
  const dates = new Intl.DateTimeFormat(props.locale, {
    dateStyle: 'medium',
    timeStyle: 'short',
  })
  return (
    <div className='wallet-top-up-status'>
      <PaymentProgress step={0} />
      <div className='wallet-top-up-status-card'>
        <span className='wallet-top-up-status-icon' aria-hidden='true'>
          <RotateCcw />
        </span>
        <div>
          <h3>{t('Continue an earlier payment')}</h3>
          <p>
            {t(
              'We’ll check the original payment first. Don’t pay again while its status is unknown.'
            )}
          </p>
        </div>
      </div>
      {props.items.map((item) => (
        <Button
          key={item.id}
          variant='ghost'
          className='wallet-top-up-candidate'
          onClick={() => props.onSelect(item.id)}
        >
          <strong>
            {formatTopUpAmount(
              item.paymentAmount,
              item.paymentCurrency,
              props.locale
            )}
          </strong>
          {item.createdAt && (
            <time dateTime={item.createdAt}>
              {dates.format(new Date(item.createdAt))}
            </time>
          )}
          <span>{t('Continue')}</span>
        </Button>
      ))}
    </div>
  )
}

export function TopUpHistory(props: {
  items?: WalletCredit[]
  pending: boolean
  locale: string
  retry?: () => void
  loadMore?: () => void
  loadingMore?: boolean
}) {
  const { t } = useTranslation()
  const dates = new Intl.DateTimeFormat(props.locale, { dateStyle: 'medium' })
  if (props.pending) return <Skeleton className='h-24 rounded-2xl' />
  return (
    <div className='wallet-top-up-history'>
      {props.items?.length === 0 && (
        <p className='wallet-top-up-note'>{t('No credits yet.')}</p>
      )}
      {props.items?.map((item) => (
        <article key={item.id}>
          <div className='wallet-top-up-history-meta'>
            <strong data-state={item.state}>
              <WalletOrderState state={item.state} />
            </strong>
            <time dateTime={item.createdAt}>
              {dates.format(new Date(item.createdAt))}
            </time>
          </div>
          <dl>
            {item.payment && (
              <div>
                <dt>{t('Paid')}</dt>
                <dd>
                  {formatPaymentCurrencyAmount(
                    item.payment.amount,
                    item.payment.currency,
                    props.locale
                  )}
                </dd>
              </div>
            )}
            <div>
              <dt>{t('Balance credit')}</dt>
              <dd>{formatTopUpAmount(item.amountUsd, 'USD', props.locale)}</dd>
            </div>
          </dl>
        </article>
      ))}
      {props.retry ? (
        <Button variant='ghost' onClick={props.retry}>
          {t('Retry')}
        </Button>
      ) : (
        props.loadMore && (
          <Button
            variant='ghost'
            onClick={props.loadMore}
            disabled={props.loadingMore}
          >
            {t('Load older')}
          </Button>
        )
      )}
    </div>
  )
}
