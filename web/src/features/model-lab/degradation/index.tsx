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
import { Link } from '@tanstack/react-router'
import { Loader2, RefreshCw, Settings2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'

import { ModelLabNavigation } from '../components/model-lab-navigation'
import type { ModelLabTab } from '../types'
import { DegradationOverview } from './components/degradation-overview'
import { DegradationTargetList } from './components/degradation-target-list'
import { useDegradationTestBoard } from './use-degradation-test-board'

export function DegradationTestPage(props?: {
  activeTab?: ModelLabTab
  onTabChange?: (tab: ModelLabTab) => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const board = useDegradationTestBoard()
  return (
    <SectionPageLayout stackActionsOnMobile>
      <SectionPageLayout.Title>{t('Degradation Test')}</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        {board.canManage ? (
          <>
            <Button
              size='sm'
              variant='outline'
              disabled={board.inspectMutation.isPending || board.isInspecting}
              onClick={() => board.inspectMutation.mutate()}
            >
              {board.inspectMutation.isPending || board.isInspecting ? (
                <Loader2 className='mr-1.5 size-4 animate-spin' />
              ) : (
                <RefreshCw className='mr-1.5 size-4' />
              )}
              {board.isInspecting
                ? t('Inspecting ({{done}}/{{total}})', {
                    done: board.activeTask?.processed ?? 0,
                    total: board.activeTask?.total ?? 0,
                  })
                : t('Run Inspection Now')}
            </Button>
            <Button
              size='sm'
              variant='outline'
              render={
                <Link
                  to='/system-settings/operations/$section'
                  params={{ section: 'model-lab' }}
                />
              }
            >
              <Settings2 className='mr-1.5 size-4' />
              {t('Manage Model Lab')}
            </Button>
          </>
        ) : null}
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        {props?.activeTab && props.onTabChange ? (
          <div className='mb-4'>
            <ModelLabNavigation
              activeTab={props.activeTab}
              onTabChange={props.onTabChange}
            />
          </div>
        ) : null}
        {board.boardQuery.isLoading ? <LoadingState /> : null}
        {board.boardQuery.isError ? (
          <ErrorState
            description={
              board.boardQuery.error instanceof Error
                ? board.boardQuery.error.message
                : undefined
            }
            onRetry={() => void board.boardQuery.refetch()}
          />
        ) : null}
        {!board.boardQuery.isLoading && !board.boardQuery.isError ? (
          <div className='space-y-4'>
            <DegradationOverview
              rows={board.targetRows}
              summaryMeta={board.summaryMeta}
              scheduleSummary={board.scheduleSummary}
              nextRunAt={board.nextRunAt}
              locale={locale}
            />
            <DegradationTargetList
              rows={board.targetRows}
              caseMap={board.caseMap}
              locale={locale}
              cadencePill={board.cadencePill}
              nextRunAt={board.nextRunAt}
              expanded={board.expanded}
              onToggleRow={board.handleToggleRow}
              onSelectWindow={board.handleSelectWindow}
              onCloseDetails={() => board.setExpanded(null)}
            />
          </div>
        ) : null}
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
