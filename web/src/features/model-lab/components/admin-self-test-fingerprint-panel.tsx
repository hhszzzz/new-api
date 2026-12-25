import { Loader2, Play, Square } from 'lucide-react'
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

import { CopyButton } from '@/components/copy-button'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { TabsContent } from '@/components/ui/tabs'
import { formatNumber } from '@/lib/format'

import { modelLabSampleStateLabel } from '../lib/display'
import { CandidateBars } from './candidate-bars'
import { FingerprintVerdictBadge } from './result-status-badge'
import { SelfTestHistoryList } from './self-test-history-list'
import type { useAdminSelfTestPanelController } from './use-admin-self-test-panel-controller'

type AdminSelfTestPanelController = ReturnType<
  typeof useAdminSelfTestPanelController
>

export function AdminSelfTestFingerprintPanel(props: {
  controller: AdminSelfTestPanelController
}) {
  const { t } = useTranslation()
  const {
    samples,
    fpRunning,
    setSamplesOverride,
    setStrictOverride,
    strict,
    includeTokenizerProbe,
    setTokenizerOverride,
    model,
    handleRunFingerprint,
    fpAbortRef,
    liveSamples,
    locale,
    liveFpResult,
    liveFpDetails,
    liveFpReportJSON,
    fpHistoryQuery,
    setSelectedHistoryResult,
  } = props.controller
  return (
    <TabsContent value='fingerprint' className='space-y-4'>
      <div className='grid gap-3 sm:grid-cols-3'>
        <div className='flex items-center justify-between gap-3 rounded-lg border px-3.5 py-2.5'>
          <Label htmlFor='admin-fp-samples' className='text-xs font-medium'>
            {t('Sampling Rounds')}
          </Label>
          <Select
            value={String(samples)}
            disabled={fpRunning}
            onValueChange={(val) => {
              const next = Number(val)
              if (next >= 1 && next <= 3) {
                setSamplesOverride(next)
                if (next < 3) setStrictOverride(false)
              }
            }}
          >
            <SelectTrigger id='admin-fp-samples' className='h-8 w-28 text-xs'>
              <SelectValue>
                {t('{{count}} samples', { count: samples })}
              </SelectValue>
            </SelectTrigger>
            <SelectContent>
              <SelectItem value='1'>
                {t('{{count}} samples', { count: 1 })}
              </SelectItem>
              <SelectItem value='2'>
                {t('{{count}} samples', { count: 2 })}
              </SelectItem>
              <SelectItem value='3'>
                {t('{{count}} samples', { count: 3 })}
              </SelectItem>
            </SelectContent>
          </Select>
        </div>

        <div className='flex items-center justify-between gap-3 rounded-lg border px-3.5 py-2.5'>
          <div className='min-w-0'>
            <Label htmlFor='admin-fp-strict' className='text-xs font-medium'>
              {t('Strict Mode')}
            </Label>
            <p className='text-muted-foreground truncate text-[11px]'>
              {t('Requires 3 complete samples')}
            </p>
          </div>
          <Switch
            id='admin-fp-strict'
            checked={strict}
            disabled={fpRunning || samples < 3}
            onCheckedChange={setStrictOverride}
          />
        </div>

        <div className='flex items-center justify-between gap-3 rounded-lg border px-3.5 py-2.5'>
          <div className='min-w-0'>
            <Label htmlFor='admin-fp-tokenizer' className='text-xs font-medium'>
              {t('Tokenizer Auxiliary Probe')}
            </Label>
            <p className='text-muted-foreground truncate text-[11px]'>
              {t('Adds 7 lightweight token probes')}
            </p>
          </div>
          <Switch
            id='admin-fp-tokenizer'
            checked={includeTokenizerProbe}
            disabled={fpRunning}
            onCheckedChange={setTokenizerOverride}
          />
        </div>
      </div>

      <div className='flex items-center gap-2'>
        <Button
          type='button'
          size='sm'
          disabled={fpRunning || !model.trim()}
          onClick={() => void handleRunFingerprint()}
        >
          {fpRunning ? (
            <Loader2 className='mr-1.5 size-4 animate-spin' />
          ) : (
            <Play className='mr-1.5 size-4' />
          )}
          {fpRunning ? t('Sampling...') : t('Start Fingerprint Detection')}
        </Button>
        {fpRunning ? (
          <Button
            type='button'
            size='sm'
            variant='outline'
            onClick={() => fpAbortRef.current?.abort()}
          >
            <Square className='mr-1.5 size-3.5' />
            {t('Stop')}
          </Button>
        ) : null}
      </div>

      {Object.keys(liveSamples).length > 0 ? (
        <div className='grid gap-2.5 sm:grid-cols-3'>
          {Object.values(liveSamples)
            .sort((a, b) => a.index - b.index)
            .map((sample) => (
              <div key={sample.index} className='rounded-lg border p-3 text-xs'>
                <div className='flex items-center justify-between gap-2'>
                  <span className='font-medium'>
                    {t('Sample #{{num}}', { num: sample.index })}
                  </span>
                  <Badge variant='outline'>
                    {modelLabSampleStateLabel(sample.state, t)}
                  </Badge>
                </div>
                <div className='text-muted-foreground mt-1.5 space-y-0.5 tabular-nums'>
                  <div>
                    {t('Parsed numbers')}: {sample.parsed_count}/
                    {sample.expected_count || 100}
                  </div>
                  {sample.latency_ms > 0 ? (
                    <div>
                      {t('Latency')}: {formatNumber(sample.latency_ms, locale)}{' '}
                      ms
                    </div>
                  ) : null}
                </div>
              </div>
            ))}
        </div>
      ) : null}

      {liveFpResult ? (
        <div className='space-y-3 rounded-lg border p-3.5'>
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <div className='flex items-center gap-2'>
              <span className='text-sm font-semibold'>
                {liveFpDetails?.prediction_name ||
                  liveFpResult.detected_model ||
                  liveFpResult.model_name}
              </span>
              <FingerprintVerdictBadge verdict={liveFpResult.verdict} />
            </div>
            <CopyButton
              value={liveFpReportJSON}
              size='sm'
              variant='outline'
              tooltip={t('Copy JSON report')}
            >
              <span className='ml-1 text-xs'>{t('Copy JSON')}</span>
            </CopyButton>
          </div>
          {liveFpDetails?.candidates && liveFpDetails.candidates.length > 0 ? (
            <CandidateBars
              candidates={liveFpDetails.candidates}
              maxItems={6}
              locale={locale}
              verdict={liveFpResult.verdict}
            />
          ) : null}
        </div>
      ) : null}

      <SelfTestHistoryList
        suite='fingerprint'
        items={fpHistoryQuery.data ?? []}
        onSelectResult={setSelectedHistoryResult}
      />
    </TabsContent>
  )
}
