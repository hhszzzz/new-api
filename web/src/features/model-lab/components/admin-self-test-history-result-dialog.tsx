import { useTranslation } from 'react-i18next'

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
import { Response } from '@/components/ai-elements/response'
import { CopyButton } from '@/components/copy-button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { formatNumber } from '@/lib/format'

import { modelLabProbeLabel } from '../lib/display'
import type { BoardResultDTO, FingerprintDetails } from '../types'
import { CandidateBars } from './candidate-bars'
import {
  FingerprintVerdictBadge,
  ResultStatusBadge,
} from './result-status-badge'
import { SvgSandboxFrame } from './svg-sandbox-frame'

export function AdminSelfTestHistoryResultDialog(props: {
  result: BoardResultDTO | null
  reportJson: string
  fingerprintDetails: FingerprintDetails | null
  locale?: string
  onOpenChange: (open: boolean) => void
}) {
  const { t } = useTranslation()
  return (
    <Dialog open={props.result !== null} onOpenChange={props.onOpenChange}>
      <DialogContent className='max-h-[85vh] overflow-y-auto sm:max-w-2xl'>
        {props.result ? (
          <>
            <DialogHeader>
              <div className='flex flex-wrap items-center justify-between gap-2 pr-6'>
                <DialogTitle className='truncate text-base'>
                  {modelLabProbeLabel(
                    props.result.probe_key,
                    props.result.probe_label,
                    t
                  )}
                </DialogTitle>
                <div className='flex items-center gap-1.5'>
                  {props.result.suite === 'fingerprint' ? (
                    <FingerprintVerdictBadge verdict={props.result.verdict} />
                  ) : (
                    <ResultStatusBadge status={props.result.status} />
                  )}
                  <CopyButton
                    value={props.reportJson}
                    size='sm'
                    variant='ghost'
                    tooltip={t('Copy JSON report')}
                  />
                </div>
              </div>
              <DialogDescription className='font-mono text-xs'>
                {props.result.model_name}
                {props.result.group_name ? ` · ${props.result.group_name}` : ''}
                {props.result.latency_ms > 0
                  ? ` · ${formatNumber(props.result.latency_ms, props.locale)} ms`
                  : ''}
              </DialogDescription>
            </DialogHeader>

            <div className='space-y-3'>
              {props.result.summary ? (
                <p className='text-muted-foreground text-xs leading-relaxed'>
                  {props.result.summary}
                </p>
              ) : null}

              {props.result.artifact_type === 'svg' &&
              props.result.artifact_content ? (
                <SvgSandboxFrame
                  svg={props.result.artifact_content}
                  title={props.result.model_name}
                  heightClassName='aspect-[16/10] max-h-96 w-full'
                  compact
                />
              ) : null}

              {props.result.artifact_type !== 'svg' &&
              props.result.artifact_content ? (
                <div className='bg-muted/20 max-h-80 overflow-auto rounded-lg border p-3 text-xs'>
                  {props.result.artifact_type === 'markdown' ? (
                    <Response>{props.result.artifact_content}</Response>
                  ) : (
                    <pre className='break-words whitespace-pre-wrap'>
                      {props.result.artifact_content}
                    </pre>
                  )}
                </div>
              ) : null}

              {props.fingerprintDetails?.candidates &&
              props.fingerprintDetails.candidates.length > 0 ? (
                <div className='rounded-lg border p-3'>
                  <CandidateBars
                    candidates={props.fingerprintDetails.candidates}
                    maxItems={8}
                    locale={props.locale}
                    verdict={props.result.verdict}
                  />
                </div>
              ) : null}
            </div>
          </>
        ) : null}
      </DialogContent>
    </Dialog>
  )
}
