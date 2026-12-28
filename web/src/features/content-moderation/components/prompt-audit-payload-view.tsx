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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Button } from '@/components/ui/button'
import { Separator } from '@/components/ui/separator'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

import { promptAuditPayloadSources } from '../lib'
import { promptAuditScopeLabel } from '../scopes'

/** A stored scan snapshot, not the raw request or a reconstructed conversation. */
export const PROMPT_AUDIT_PAYLOAD_DISPLAY_HEIGHT_PX = 320

export function PromptAuditPayloadView(props: {
  payload?: string
  truncated?: boolean
  background?: boolean
  stored?: boolean
  pending?: boolean
  onRefresh?: () => void
  preferOutput?: boolean
  displayHeight?: number
}) {
  const { t } = useTranslation()
  const allSources = promptAuditPayloadSources(props.payload)
  const sources = props.preferOutput
    ? allSources.filter((source) => source.output)
    : allSources
  const [selectedKey, setSelectedKey] = useState<string | null>(null)
  let defaultSource = sources[0]
  if (props.preferOutput) {
    defaultSource = sources.find((source) => source.output) ?? defaultSource
  } else if (props.stored) {
    defaultSource =
      sources.find((source) => source.scope === 'user') ??
      sources.find((source) => source.scope === 'task') ??
      defaultSource
  }
  const activeSource =
    sources.find((source) => source.key === selectedKey) ?? defaultSource
  let emptyMessage = t('No inspected content retained')
  if (props.stored) emptyMessage = t('No content snapshot retained')
  if (props.pending) {
    emptyMessage = t(
      'Content is temporarily unavailable. Refresh details to try again.'
    )
  }
  const displayHeight =
    props.displayHeight ?? PROMPT_AUDIT_PAYLOAD_DISPLAY_HEIGHT_PX
  return (
    <>
      {!activeSource ? (
        <div className='flex flex-wrap items-center justify-between gap-3 p-3'>
          <p className='text-muted-foreground text-xs'>{emptyMessage}</p>
          {props.pending && props.onRefresh && (
            <Button variant='outline' size='sm' onClick={props.onRefresh}>
              {t('Refresh details')}
            </Button>
          )}
        </div>
      ) : (
        <Tabs
          value={activeSource.key}
          onValueChange={(value) => setSelectedKey(String(value))}
          className='min-w-0 gap-0'
        >
          <div className='flex min-w-0 items-center gap-2 px-3 py-2'>
            <div className='min-w-0 flex-1 overflow-x-auto'>
              <TabsList className='min-w-max justify-start'>
                {sources.map((source) => {
                  let label = t('Unknown source')
                  if (source.output) {
                    label = t('Generated output')
                  } else if (source.scope) {
                    label = promptAuditScopeLabel(source.scope, t)
                  }
                  if (props.background && source.scope === 'user') {
                    label = t('User-role content')
                  }
                  return (
                    <TabsTrigger key={source.key} value={source.key}>
                      {label}
                    </TabsTrigger>
                  )
                })}
              </TabsList>
            </div>
            <CopyButton
              value={activeSource.blocks.join('\n\n')}
              variant='ghost'
              size='sm'
              tooltip={t('Copy')}
            />
          </div>
          {sources.map((source) => (
            <TabsContent
              key={source.key}
              value={source.key}
              tabIndex={0}
              className='focus-visible:ring-ring/50 min-w-0 space-y-3 p-3 focus-visible:ring-2 focus-visible:ring-inset'
            >
              {Array.from(source.blocks.entries(), ([position, text]) => (
                <div
                  key={`${source.key}-${position}`}
                  className='min-w-0 overflow-y-auto overscroll-contain rounded-md border p-3'
                  style={{ maxHeight: `${displayHeight}px` }}
                >
                  {position > 0 && <Separator className='mb-3' />}
                  <pre className='font-mono text-sm leading-relaxed [overflow-wrap:anywhere] break-words whitespace-pre-wrap'>
                    {text}
                  </pre>
                </div>
              ))}
            </TabsContent>
          ))}
        </Tabs>
      )}
      {props.truncated && (
        <p className='text-muted-foreground border-t px-3 py-2 text-xs'>
          {props.stored
            ? t('Content snapshot was truncated to the retention limit.')
            : t('Inspected content was truncated to the retention limit.')}
        </p>
      )}
    </>
  )
}
