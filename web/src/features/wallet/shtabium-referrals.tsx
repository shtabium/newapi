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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Loader2 } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { toIntlLocale } from '@/i18n/languages'
import { formatPaymentCurrencyAmount } from '@/lib/currency'
import { formatNumber } from '@/lib/format'

import { AffiliateRewardsCard } from './components/affiliate-rewards-card'
import {
  walletErrorCode,
  walletRead,
  walletWrite,
  type ReferralSummary,
  type ReferralTransfer,
  type ReferralTransferLimits,
} from './shtabium-api'
import { WalletError, WalletOrderState } from './shtabium-wallet-ui'

const pendingTransferSchema = z.object({
  transferId: z.uuid(),
  amountUsd: z.string(),
  expectedRevision: z.number().int().positive(),
})
type TransferDraft = z.infer<typeof pendingTransferSchema>
const referralLocales: Partial<Record<string, string>> = {
  'zh-CN': 'zh-Hans',
  'zh-TW': 'zh-Hant',
}

export function ShtabiumReferrals({ sid }: { sid: string }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage ?? i18n.language)
  const client = useQueryClient()
  const prefix = ['shtabium-wallet', sid] as const
  const storageKey = `newapi:shtabium-wallet:${sid}:referral-transfer`
  const [transfer, setTransfer] = useState<TransferDraft | null>(() => {
    try {
      return pendingTransferSchema.parse(
        JSON.parse(sessionStorage.getItem(storageKey) ?? 'null')
      )
    } catch {
      return null
    }
  })
  const [submitted, setSubmitted] = useState(false)
  const [open, setOpen] = useState(false)
  const [amount, setAmount] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()
  const inProgress = useRef(false)

  const overview = useQuery({
    queryKey: [...prefix, 'referrals'],
    queryFn: ({ signal }) => walletRead<ReferralSummary>('/referrals', signal),
    retry: false,
  })
  const limits = useQuery({
    queryKey: [...prefix, 'transfer-limits'],
    queryFn: ({ signal }) =>
      walletRead<ReferralTransferLimits>('/referrals/transfer-limits', signal),
    enabled: overview.data != null && Number(overview.data.availableUsd) > 0,
    retry: false,
  })
  const readTransfer = useQuery({
    queryKey: [...prefix, 'transfer', transfer?.transferId],
    queryFn: async ({ signal }) =>
      (
        await walletRead<{ item: ReferralTransfer | null }>(
          `/referrals/transfers/${transfer?.transferId}`,
          signal
        )
      ).item,
    enabled: transfer != null,
    refetchInterval: (query) => {
      const state = query.state.data?.state
      return query.state.error ||
        state === 'transferred' ||
        state === 'cancelled' ||
        state === 'rejected'
        ? false
        : 4_000
    },
    retry: false,
  })
  const transferState = readTransfer.data?.state
  const settled =
    transferState === 'transferred' ||
    transferState === 'cancelled' ||
    transferState === 'rejected'
  const transferPending = transfer != null && !settled
  useEffect(() => {
    if (
      transferState === 'transferred' ||
      transferState === 'cancelled' ||
      transferState === 'rejected'
    ) {
      void client.invalidateQueries({
        queryKey: ['shtabium-wallet', sid, 'balance'],
      })
      void client.invalidateQueries({
        queryKey: ['shtabium-wallet', sid, 'referrals'],
      })
      void client.invalidateQueries({
        queryKey: ['shtabium-wallet', sid, 'transfer-limits'],
      })
    }
  }, [client, sid, transferState])

  const submit = async () => {
    if (inProgress.current) return
    inProgress.current = true
    setBusy(true)
    setError(undefined)
    let next: TransferDraft | null = null
    try {
      if (transferPending) {
        next = transfer
      } else if (
        limits.data?.canTransfer &&
        /^(?:0|[1-9]\d{0,19})(?:\.\d{1,18})?$/.test(amount) &&
        Number(amount) > 0
      ) {
        next = {
          transferId: crypto.randomUUID(),
          amountUsd: amount,
          expectedRevision: limits.data.revision,
        }
      }
      if (!next) throw new Error('amount_out_of_bounds')
      try {
        sessionStorage.setItem(storageKey, JSON.stringify(next))
      } catch {
        throw new Error('wallet_storage_unavailable')
      }
      setTransfer(next)
      await walletWrite('/referrals/transfers', next, next.transferId)
      setSubmitted(true)
      void client.invalidateQueries({
        queryKey: [...prefix, 'transfer', next.transferId],
      })
      setOpen(false)
    } catch (err) {
      const code = walletErrorCode(err)
      if (
        code === 'revision_conflict' ||
        code === 'amount_out_of_bounds' ||
        code === 'insufficient_referral_funds'
      ) {
        if (next) sessionStorage.removeItem(storageKey)
        setTransfer(null)
        void limits.refetch()
      }
      setError(code)
    } finally {
      inProgress.current = false
      setBusy(false)
    }
  }

  if (overview.isPending) {
    return (
      <AffiliateRewardsCard
        user={null}
        affiliateLink=''
        onTransfer={() => {}}
        loading
      />
    )
  }
  if (overview.error || !overview.data) {
    const code = walletErrorCode(overview.error)
    return (
      <div className='grid gap-2'>
        <WalletError code={code} />
        {code === 'wallet_reconnect' && (
          <Button
            className='w-fit'
            variant='outline'
            onClick={() => void overview.refetch()}
          >
            {t('Retry')}
          </Button>
        )}
      </div>
    )
  }
  const account = overview.data
  const descriptions = account.copy?.description
  const descriptionLocale = referralLocales[locale ?? 'en'] ?? locale ?? 'en'
  const invite =
    account.linkCode && /^[A-Za-z0-9_-]{32}$/.test(account.linkCode)
      ? new URL(`/wallet?invite=${account.linkCode}`, window.location.origin)
          .href
      : ''
  return (
    <div className='grid gap-2'>
      <AffiliateRewardsCard
        user={null}
        affiliateLink={invite}
        onTransfer={() => {
          setSubmitted(false)
          setAmount('')
          setError(undefined)
          setOpen(true)
        }}
        core={{
          description: descriptions?.[descriptionLocale] ?? descriptions?.en,
          available: formatPaymentCurrencyAmount(
            account.availableUsd,
            'USD',
            locale
          ),
          earned: formatPaymentCurrencyAmount(account.earnedUsd, 'USD', locale),
          invited: formatNumber(account.invitedCount, locale),
          canTransfer: !transferPending && limits.data?.canTransfer === true,
          hasRewards: Number(account.availableUsd) > 0,
        }}
      />
      {transfer && (
        <div
          className='flex flex-wrap items-center justify-between gap-2 rounded-lg border p-3 text-sm'
          role='status'
        >
          <span>
            {t('Transfer to Balance')} ·{' '}
            {formatPaymentCurrencyAmount(transfer.amountUsd, 'USD', locale)}
          </span>
          <span className='text-muted-foreground'>
            <WalletOrderState state={transferState ?? 'pending'} />
          </span>
          {transferPending && !submitted && !readTransfer.data && (
            <Button
              variant='outline'
              size='sm'
              onClick={() => {
                setError(undefined)
                setOpen(true)
              }}
            >
              {t('Resume transfer')}
            </Button>
          )}
          {walletErrorCode(readTransfer.error) === 'wallet_reconnect' && (
            <Button
              variant='outline'
              size='sm'
              onClick={() => void readTransfer.refetch()}
            >
              {t('Retry')}
            </Button>
          )}
        </div>
      )}
      <Dialog
        open={open}
        onOpenChange={(value) => {
          if (!busy) setOpen(value)
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('Transfer to Balance')}</DialogTitle>
            <DialogDescription>
              {t('Transfer available referral rewards to your wallet.')}
            </DialogDescription>
          </DialogHeader>
          {error && <WalletError code={error} />}
          {error === 'wallet_reconnect' && (
            <Button variant='outline' onClick={() => void submit()}>
              {t('Retry')}
            </Button>
          )}
          <div className='grid gap-2'>
            <Label htmlFor='shtabium-transfer-amount'>
              {t('Amount')} · USD
            </Label>
            <div className='flex gap-2'>
              <Input
                id='shtabium-transfer-amount'
                inputMode='decimal'
                autoComplete='off'
                maxLength={40}
                value={transferPending ? transfer.amountUsd : amount}
                disabled={busy || transferPending}
                onChange={(event) =>
                  setAmount(event.target.value.replace(',', '.'))
                }
              />
              {!transferPending && limits.data?.canTransfer && (
                <Button
                  variant='outline'
                  disabled={busy}
                  onClick={() => setAmount(limits.data.maximumUsd)}
                >
                  {t('Max')}
                </Button>
              )}
            </div>
            {!transferPending && limits.data?.canTransfer && (
              <p className='text-muted-foreground text-xs'>
                {formatPaymentCurrencyAmount(
                  limits.data.minimumUsd,
                  'USD',
                  locale
                )}{' '}
                –{' '}
                {formatPaymentCurrencyAmount(
                  limits.data.maximumUsd,
                  'USD',
                  locale
                )}
              </p>
            )}
          </div>
          <DialogFooter>
            <Button
              variant='outline'
              onClick={() => setOpen(false)}
              disabled={busy}
            >
              {t('Cancel')}
            </Button>
            <Button
              onClick={submit}
              disabled={busy || (!transferPending && !amount)}
            >
              {busy && <Loader2 className='animate-spin' />}
              {t('Transfer')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
