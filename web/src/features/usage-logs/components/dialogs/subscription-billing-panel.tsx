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

import { formatSubscriptionName } from '@/features/subscriptions/lib'
import { formatLogQuota } from '@/lib/format'

import type { UsageLog } from '../../data/schema'
import type { LogOtherData } from '../../types'
import { DetailRow, DetailSection } from './log-detail-layout'

type Props = {
  log: UsageLog
  other: LogOtherData | null
  isSubscription: boolean
}

export function SubscriptionBillingPanel(props: Props) {
  const { t } = useTranslation()
  const { log, other, isSubscription } = props
  return (
    <>
      {/* Subscription billing details */}
      {isSubscription && other && (
        <DetailSection label={t('Subscription Billing')}>
          <DetailRow
            label={t('Subscription')}
            value={formatSubscriptionName(
              { upgrade_group: other.subscription_group },
              other.subscription_plan_title,
              t
            )}
          />
          <DetailRow
            label={t('Deducted by subscription')}
            value={formatLogQuota(log.quota)}
            mono
          />
        </DetailSection>
      )}
    </>
  )
}
