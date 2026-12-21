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
import { isAxiosError } from 'axios'

import { api } from '@/lib/api'

const walletPath = '/api/user/shtabium-wallet'
const options = { skipErrorHandler: true, skipBusinessError: true }

export type WalletSession = {
  enabled: boolean
  configured: boolean
  linked?: boolean
  connected: boolean
  invitationUnavailable?: boolean
}

export type PaymentMethod = 'crypto' | 'rub'
export type PaymentCurrency = 'USD' | 'RUB'

export type CheckoutPolicy = {
  enabled: boolean
  betaPaymentEnabled?: boolean
  amountOptions: {
    amountUsd: string
    creditUsd: string
    bonusUsd: string
  }[]
  rubAmountOptions: {
    amountRub: string
    basedOnUsd: string
  }[]
  rubEnabled: boolean
  preferRub?: boolean
  checkoutOrigin: string | null
  tosRevision: string
  tosUrl: string | null
  minPaidUsd: string | null
  maxPaidUsd: string | null
}

export type WalletQuote = {
  quoteId: string
  betaPayment?: boolean
  paymentCurrency: PaymentCurrency
  paymentAmount: string
  creditUsd: string
  bonusUsd?: string
  expiresAt: string
  tosRevision: string
}

export type WalletOrder = {
  id: string
  state: string
  revision: number
  paymentCurrency: PaymentCurrency
  paymentAmount: string
  creditUsd: string
  invoiceExpiresAt: string | null
  attempts: { id: string; state: string; checkoutUrl: string | null }[]
}

export type WalletOrderCandidate = Pick<
  WalletOrder,
  'id' | 'state' | 'paymentCurrency' | 'paymentAmount'
> & {
  createdAt?: string
}

export type WalletCredit = {
  id: string
  amountUsd: string
  state: string
  createdAt: string
  payment?: { currency: PaymentCurrency; amount: string } | null
}

export type ReferralSummary = {
  linkCode: string | null
  availableUsd: string
  earnedUsd: string
  invitedCount: number
  paidTopupCap: number
  copy?: { description: Record<string, string> }
}

export type ReferralTransferLimits = {
  minimumUsd: string
  maximumUsd: string
  incrementUsd: string
  canTransfer: boolean
  revision: number
}

export type ReferralTransfer = { id: string; state: string }

type Operation<T> = {
  state: string
  result: T | null
  errorCode: string | null
}

export async function walletRead<T>(
  path: string,
  signal?: AbortSignal
): Promise<T> {
  const response = await api.get<T>(walletPath + path, {
    ...options,
    signal,
    // TanStack Query coalesces owned reads. A new observer needs its own
    // request when the original observer has just aborted its signal.
    disableDuplicate: signal !== undefined,
  })
  // The trusted edge may supply a country hint on authenticated wallet reads.
  const country = response.headers?.['x-shtabium-country']
  if (
    path === '/policy' &&
    typeof country === 'string' &&
    /^[A-Z]{2}$/.test(country)
  ) {
    return { ...response.data, preferRub: country === 'RU' }
  }
  return response.data
}

export async function walletWrite<T>(
  path: string,
  body: object,
  key?: string
): Promise<T> {
  const response = await api.post<T>(walletPath + path, body, {
    ...options,
    headers: key ? { 'Idempotency-Key': key } : undefined,
  })
  return response.data
}

export async function walletOperation<T>(
  path: string,
  body: object,
  key: string
): Promise<T> {
  const response = await walletWrite<Operation<T>>(path, body, key)
  if (response.state !== 'succeeded' || !response.result) {
    throw new Error(response.errorCode ?? 'wallet_operation_pending')
  }
  return response.result
}

export function walletErrorCode(error: unknown): string {
  if (isAxiosError<{ error?: { code?: string } }>(error)) {
    return error.response?.data?.error?.code ?? 'wallet_core_unavailable'
  }
  return error instanceof Error ? error.message : 'wallet_core_unavailable'
}

export function checkoutLink(
  raw: string | null | undefined,
  origin: string | null
): string | null {
  if (!raw || !origin) return null
  try {
    const url = new URL(raw)
    if (
      url.protocol === 'https:' &&
      url.origin === origin &&
      !url.username &&
      !url.password &&
      /^\/(?:pay|checkout)\/[A-Za-z0-9_-]{43}$/.test(url.pathname) &&
      !url.search &&
      !url.hash
    ) {
      url.hash = 'shtabium-return=web'
      return url.href
    }
  } catch {
    // A malformed or foreign checkout URL stays unavailable.
  }
  return null
}
