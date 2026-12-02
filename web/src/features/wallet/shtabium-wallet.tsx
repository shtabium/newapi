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
import { useQuery } from '@tanstack/react-query'
import { WalletCards } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { TitledCard } from '@/components/ui/titled-card'
import { getSelf } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { WalletStatsCard } from './components/wallet-stats-card'
import type { WalletSession } from './shtabium-api'
import { ShtabiumReferrals } from './shtabium-referrals'
import { ShtabiumTopUp } from './shtabium-top-up'
import { WalletError } from './shtabium-wallet-ui'
import type { UserWalletData } from './types'

type ShtabiumWalletProps = {
  session: WalletSession
  retryConnection?: () => void
  invite?: string
  initialShowHistory?: boolean
}

export function ShtabiumWallet(props: ShtabiumWalletProps) {
  const { t } = useTranslation()
  const sid = useAuthStore((state) => state.auth.session?.sid) ?? ''
  const account = useQuery({
    queryKey: ['shtabium-wallet', sid, 'balance'],
    queryFn: async () => {
      const response = await getSelf()
      if (!response.success || !response.data) {
        throw new Error('wallet_core_unavailable')
      }
      return response.data as UserWalletData
    },
  })
  const { session } = props
  let connectionMessage = t(
    'Your wallet is being connected. Try again in a moment.'
  )
  if (!session.configured) {
    connectionMessage = t('Shtabium payments are currently unavailable.')
  } else if (!session.linked) {
    connectionMessage = t('Link your Shtabium account in Security & Access.')
  }
  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Wallet')}</SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <div className='mx-auto flex w-full max-w-[46rem] flex-col gap-4 sm:gap-5'>
          {session.invitationUnavailable && (
            <Alert role='status'>
              <AlertDescription>
                {t('The referral invitation could not be applied.')}
              </AlertDescription>
            </Alert>
          )}
          {account.isError && !account.data ? (
            <WalletError code='wallet_core_unavailable' />
          ) : (
            <WalletStatsCard
              user={account.data ?? null}
              loading={account.isPending}
            />
          )}
          {session.connected ? (
            <>
              <ShtabiumTopUp
                key={sid}
                sid={sid}
                initialShowHistory={props.initialShowHistory}
              />
              <ShtabiumReferrals sid={sid} />
            </>
          ) : (
            <TitledCard
              title={t('Add Funds')}
              icon={<WalletCards />}
              iconTone='success'
              disableHoverEffect
            >
              <div className='grid gap-3'>
                <p className='text-muted-foreground text-sm'>
                  {connectionMessage}
                </p>
                {session.configured &&
                  session.linked &&
                  props.retryConnection && (
                    <Button
                      className='w-fit'
                      variant='outline'
                      onClick={props.retryConnection}
                    >
                      {t('Retry')}
                    </Button>
                  )}
              </div>
            </TitledCard>
          )}
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
