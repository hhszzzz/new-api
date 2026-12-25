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
  AlertCircle,
  CheckCircle2,
  Fingerprint,
  FlaskConical,
  Loader2,
  Play,
  Square,
  XCircle,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { cn } from '@/lib/utils'

import { modelLabCaseTitle, modelLabCategoryLabel } from '../lib/display'
import type { LiveCaseProgress } from '../lib/live-progress'
import { AdminSelfTestFingerprintPanel } from './admin-self-test-fingerprint-panel'
import { AdminSelfTestHistoryResultDialog } from './admin-self-test-history-result-dialog'
import { ResultStatusBadge } from './result-status-badge'
import { SelfTestHistoryList } from './self-test-history-list'
import { SelfTestTargetBar } from './self-test-target-bar'
import { SvgSandboxFrame } from './svg-sandbox-frame'
import type { useAdminSelfTestPanelController } from './use-admin-self-test-panel-controller'

function LiveCaseStatusIcon(props: { item: LiveCaseProgress }) {
  if (props.item.status === 'running') {
    return <Loader2 className='text-primary size-3.5 animate-spin' />
  }
  if (props.item.status === 'done' && props.item.result?.status === 'passed') {
    return <CheckCircle2 className='size-3.5 text-emerald-500' />
  }
  if (props.item.status === 'error' || props.item.result?.status === 'failed') {
    return <XCircle className='text-destructive size-3.5' />
  }
  return <AlertCircle className='text-muted-foreground size-3.5' />
}

type AdminSelfTestPanelController = ReturnType<
  typeof useAdminSelfTestPanelController
>

export function AdminSelfTestPanelView(props: {
  controller: AdminSelfTestPanelController
}) {
  const { t } = useTranslation()
  const {
    locale,
    group,
    model,
    reasoningEffort,
    setGroup,
    setModel,
    setReasoningEffort,
    suite,
    setSuite,
    selfTestCases,
    selectedCaseKeys,
    toggleCaseKey,
    degRunning,
    fpRunning,
    liveProgress,
    degAbortRef,
    degHistoryQuery,
    handleRunDegradation,
    selectedHistoryResult,
    historyFpDetails,
    historyReportJSON,
    setSelectedHistoryResult,
  } = props.controller
  return (
    <Card>
      <CardHeader>
        <CardTitle className='text-base'>
          {t('Admin Online Self-Test')}
        </CardTitle>
        <CardDescription>
          {t(
            'Run on-demand degradation or fingerprint probes directly as an administrator without exposing self-test controls on the public board.'
          )}
        </CardDescription>
      </CardHeader>
      <CardContent className='space-y-4'>
        <SelfTestTargetBar
          group={group}
          model={model}
          reasoningEffort={reasoningEffort}
          disabled={degRunning || fpRunning}
          onGroupChange={setGroup}
          onModelChange={setModel}
          onReasoningEffortChange={setReasoningEffort}
        />

        <Tabs
          value={suite}
          onValueChange={(val) =>
            setSuite(val === 'fingerprint' ? 'fingerprint' : 'degradation')
          }
          className='space-y-4'
        >
          <TabsList>
            <TabsTrigger value='degradation'>
              <FlaskConical className='mr-1.5 size-4' />
              {t('Degradation Test')}
            </TabsTrigger>
            <TabsTrigger value='fingerprint'>
              <Fingerprint className='mr-1.5 size-4' />
              {t('Fingerprint Detection')}
            </TabsTrigger>
          </TabsList>

          <TabsContent value='degradation' className='space-y-4'>
            <div className='space-y-2'>
              <div className='flex items-center justify-between text-xs'>
                <span className='font-medium'>{t('Test Cases')}</span>
                <span className='text-muted-foreground tabular-nums'>
                  {selectedCaseKeys.length}/{selfTestCases.length}
                </span>
              </div>
              <div className='grid gap-2 sm:grid-cols-2'>
                {selfTestCases.map((item) => {
                  const checked = selectedCaseKeys.includes(item.case_key)
                  return (
                    <label
                      key={item.case_key}
                      className={cn(
                        'flex cursor-pointer items-start gap-2.5 rounded-lg border px-3 py-2.5 transition-colors',
                        checked
                          ? 'border-foreground/20 bg-muted/40'
                          : 'hover:bg-muted/20'
                      )}
                    >
                      <Checkbox
                        checked={checked}
                        disabled={degRunning}
                        onCheckedChange={(val) =>
                          toggleCaseKey(item.case_key, val === true)
                        }
                        className='mt-0.5'
                      />
                      <div className='min-w-0 flex-1'>
                        <div className='flex items-center justify-between gap-2 text-xs'>
                          <span className='truncate font-medium'>
                            {modelLabCaseTitle(item.title, t)}
                          </span>
                          <span className='text-muted-foreground shrink-0'>
                            {modelLabCategoryLabel(item.category, t)}
                          </span>
                        </div>
                      </div>
                    </label>
                  )
                })}
              </div>
            </div>

            <div className='flex items-center gap-2'>
              <Button
                type='button'
                size='sm'
                disabled={degRunning || !model.trim()}
                onClick={() => void handleRunDegradation()}
              >
                {degRunning ? (
                  <Loader2 className='mr-1.5 size-4 animate-spin' />
                ) : (
                  <Play className='mr-1.5 size-4' />
                )}
                {degRunning ? t('Running Self-Test...') : t('Start Self-Test')}
              </Button>
              {degRunning ? (
                <Button
                  type='button'
                  size='sm'
                  variant='outline'
                  onClick={() => degAbortRef.current?.abort()}
                >
                  <Square className='mr-1.5 size-3.5' />
                  {t('Stop')}
                </Button>
              ) : null}
            </div>

            {Object.keys(liveProgress).length > 0 ? (
              <div className='space-y-2'>
                {Object.values(liveProgress).map((item) => {
                  const caseInfo = selfTestCases.find(
                    (c) => c.case_key === item.caseKey
                  )
                  return (
                    <div
                      key={item.caseKey}
                      className='space-y-2 rounded-lg border p-3 text-xs'
                    >
                      <div className='flex items-center justify-between gap-2'>
                        <div className='flex items-center gap-2 font-medium'>
                          <LiveCaseStatusIcon item={item} />
                          <span>
                            {caseInfo
                              ? modelLabCaseTitle(caseInfo.title, t)
                              : item.caseKey}
                          </span>
                        </div>
                        {item.result ? (
                          <ResultStatusBadge status={item.result.status} />
                        ) : null}
                      </div>
                      {item.result?.summary ? (
                        <p className='text-muted-foreground'>
                          {item.result.summary}
                        </p>
                      ) : null}
                      {item.result?.artifact_type === 'svg' &&
                      item.result.artifact_content ? (
                        <SvgSandboxFrame
                          svg={item.result.artifact_content}
                          heightClassName='h-48'
                          compact
                        />
                      ) : null}
                    </div>
                  )
                })}
              </div>
            ) : null}

            <SelfTestHistoryList
              suite='degradation'
              items={degHistoryQuery.data ?? []}
              onSelectResult={setSelectedHistoryResult}
            />
          </TabsContent>

          <AdminSelfTestFingerprintPanel controller={props.controller} />
        </Tabs>
      </CardContent>

      <AdminSelfTestHistoryResultDialog
        result={selectedHistoryResult}
        reportJson={historyReportJSON}
        fingerprintDetails={historyFpDetails}
        locale={locale}
        onOpenChange={(open) => {
          if (!open) setSelectedHistoryResult(null)
        }}
      />
    </Card>
  )
}
