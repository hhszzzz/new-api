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
import { Link } from '@tanstack/react-router'
import { Settings2 } from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { TitledCard } from '@/components/ui/titled-card'
import { toIntlLocale } from '@/i18n/languages'
import {
  ADMIN_PERMISSION_ACTIONS,
  ADMIN_PERMISSION_RESOURCES,
  hasPermission,
} from '@/lib/admin-permissions'
import { formatNumber } from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'

import { getPromptAuditStorage } from './api'
import { PromptAuditNavigation } from './components/prompt-audit-navigation'
import type { PromptAuditStorageStats } from './types'

const bytesToMiB = (bytes: number) => bytes / 1024 ** 2

function Metric(props: { label: string; value: ReactNode }) {
  return (
    <div>
      <dt className='text-muted-foreground text-sm'>{props.label}</dt>
      <dd className='mt-1 text-lg font-medium tabular-nums'>{props.value}</dd>
    </div>
  )
}

function StorageOverview(props: {
  stats: PromptAuditStorageStats
  locale: string | undefined
  t: (key: string, options?: Record<string, unknown>) => string
}) {
  const { stats, locale, t } = props
  const localLimit = stats.corpus_max_local_bytes

  return (
    <div className='grid gap-4 lg:grid-cols-2'>
      <TitledCard title={t('PostgreSQL audit metadata')}>
        <dl className='grid gap-4 sm:grid-cols-3 lg:grid-cols-1'>
          <Metric
            label={t('Daily partitions')}
            value={formatNumber(stats.partition_count, locale)}
          />
          <Metric
            label={t('Retention')}
            value={`${formatNumber(stats.retention_days, locale)} ${t('days')}`}
          />
          <Metric
            label={t('Estimated usage')}
            value={`${formatNumber(bytesToMiB(stats.estimated_bytes), locale)} MiB`}
          />
        </dl>
      </TitledCard>

      <TitledCard title={t('Training corpus local storage')}>
        <dl className='grid gap-4 sm:grid-cols-2'>
          <Metric
            label={t('Corpus buffer')}
            value={`${formatNumber(bytesToMiB(stats.corpus_buffer_bytes), locale)} MiB`}
          />
          <Metric
            label={t('Hot packs')}
            value={`${formatNumber(bytesToMiB(stats.corpus_hot_bytes), locale)} MiB`}
          />
          <Metric
            label={t('Local storage limit')}
            value={`${formatNumber(localLimit / 1024 ** 3, locale)} GiB`}
          />
          <Metric
            label={t('Pending uploads')}
            value={formatNumber(stats.pending_corpus_packs, locale)}
          />
        </dl>
      </TitledCard>
    </div>
  )
}

export function PromptAuditStorage() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const translate = (key: string, options?: Record<string, unknown>): string =>
    String(t(key, options) ?? key)
  const user = useAuthStore((state) => state.auth.user)
  const canManage = hasPermission(
    user,
    ADMIN_PERMISSION_RESOURCES.PROMPT_AUDIT,
    ADMIN_PERMISSION_ACTIONS.MANAGE
  )
  const stats = useQuery({
    queryKey: ['prompt-audit', 'storage'],
    queryFn: getPromptAuditStorage,
  })

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        {t('Content moderation logs')}
      </SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        {canManage && (
          <Button
            size='sm'
            variant='outline'
            render={<Link to='/content-moderation/settings' />}
          >
            <Settings2 data-icon='inline-start' />
            {t('Content moderation settings')}
          </Button>
        )}
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <div className='w-full space-y-6'>
          <PromptAuditNavigation />
          {stats.isPending && <LoadingState />}
          {stats.isError && (
            <ErrorState
              description={stats.error.message}
              onRetry={() => void stats.refetch()}
            />
          )}
          {stats.data && (
            <StorageOverview stats={stats.data} locale={locale} t={translate} />
          )}
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
