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
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription } from '@/components/ui/alert'

export function WalletError({ code }: { code: string }) {
  const { t } = useTranslation()
  const messages: Record<string, string> = {
    wallet_binding_pending: t(
      'Your wallet is being connected. Try again in a moment.'
    ),
    wallet_reconnect: t('Unable to complete this action. Try again.'),
    wallet_identity_not_linked: t(
      'Link your Shtabium account in Security & Access.'
    ),
    amount_out_of_bounds: t('Enter an amount within the allowed limits.'),
    payment_method_unavailable: t(
      'This payment method is currently unavailable.'
    ),
    quote_expired: t('The quote expired. Review the amount again.'),
    verified_email_required: t(
      'Verify your email in account settings to pay in rubles.'
    ),
    revision_conflict: t(
      'The order changed. Refresh its status before continuing.'
    ),
    wallet_storage_unavailable: t(
      'Allow browser session storage to start a payment.'
    ),
  }
  return (
    <Alert variant='destructive' role='alert'>
      <AlertDescription>
        {messages[code] ?? t('Unable to complete this action. Try again.')}
      </AlertDescription>
    </Alert>
  )
}

export function WalletOrderState({ state }: { state: string }) {
  const { t } = useTranslation()
  const labels: Record<string, string> = {
    credited: t('Credited'),
    applied: t('Credited'),
    transferred: t('Credited'),
    invoice_pending: t('Preparing payment'),
    awaiting_payment: t('Awaiting Payment'),
    credit_pending: t('Payment received, credit pending'),
    needs_review: t('Requires review'),
    cancelled: t('Cancelled'),
    expired: t('Expired'),
    rejected: t('Rejected'),
  }
  return <span>{labels[state] ?? t('Pending')}</span>
}
