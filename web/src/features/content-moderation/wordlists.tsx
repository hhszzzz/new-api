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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Plus } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Switch } from '@/components/ui/switch'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import {
  SettingsControlGroup,
  SettingsSwitchField,
} from '@/features/system-settings/components/settings-form-layout'
import { SettingsPageFooterStartPortal } from '@/features/system-settings/components/settings-page-context'
import {
  createServerError,
  getServerErrorMessage,
} from '@/lib/server-error-message'

import {
  deletePromptWordlist,
  getPromptAuditConfig,
  listPromptWordlists,
  syncPromptWordlist,
  updatePromptAuditConfig,
  updatePromptWordlist,
} from './api'
import { ManualWordlistDialog } from './components/manual-wordlist-dialog'
import { WordlistImportDialog } from './components/wordlist-import-dialog'
import { WordlistTestCard } from './components/wordlist-test-card'
import {
  promptAuditScopeLabel,
  promptWordlistError,
  promptWordlistStatus,
} from './scopes'
import type { PromptWordlist } from './types'

function PromptWordlistsView(props: {
  layout: 'page' | 'dialog' | 'embedded'
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [importOpen, setImportOpen] = useState(false)
  const [manualOpen, setManualOpen] = useState(false)
  const [editing, setEditing] = useState<PromptWordlist | null>(null)
  const [deleting, setDeleting] = useState<PromptWordlist | null>(null)
  const [activeTab, setActiveTab] = useState<'sources' | 'test'>('sources')
  const query = useQuery({
    queryKey: ['prompt-audit', 'wordlists'],
    queryFn: listPromptWordlists,
    refetchInterval: (currentQuery) =>
      currentQuery.state.data?.some(
        (wordlist) =>
          wordlist.status === 'pending' || wordlist.status === 'updating'
      )
        ? 2000
        : false,
    refetchIntervalInBackground: false,
  })
  const configQuery = useQuery({
    queryKey: ['prompt-audit', 'config'],
    queryFn: async () => {
      const result = await getPromptAuditConfig()
      if (!result.success || !result.data) {
        throw createServerError(result)
      }
      return result
    },
    meta: { errorToast: false },
  })
  const toggleWordFilter = useMutation({
    mutationFn: async (word_filter_enabled: boolean) => {
      const result = await updatePromptAuditConfig({ word_filter_enabled })
      if (!result.success || !result.data) {
        throw createServerError(result)
      }
      return result
    },
    meta: { errorToast: false },
    onSuccess: (result) => {
      queryClient.setQueryData(['prompt-audit', 'config'], result)
    },
    onError: (err) => {
      toast.error(getServerErrorMessage(err))
    },
  })
  const update = useMutation({
    mutationFn: (input: {
      id: string
      enabled?: boolean
      auto_update?: boolean
      action?: PromptWordlist['action']
    }) => updatePromptWordlist(input.id, input),
    onSuccess: () =>
      queryClient.invalidateQueries({
        queryKey: ['prompt-audit', 'wordlists'],
      }),
  })
  const sync = useMutation({
    mutationFn: syncPromptWordlist,
    onSuccess: () =>
      queryClient.invalidateQueries({
        queryKey: ['prompt-audit', 'wordlists'],
      }),
  })
  const remove = useMutation({
    mutationFn: deletePromptWordlist,
    onSuccess: async () => {
      setDeleting(null)
      await queryClient.invalidateQueries({ queryKey: ['prompt-audit'] })
    },
  })
  const columns: StaticDataTableColumn<PromptWordlist>[] = [
    {
      id: 'name',
      header: t('Sensitive word source'),
      cell: (row) => (
        <div className='max-w-sm space-y-1 py-2'>
          <p className='font-medium'>
            {row.id === 'manual' ? t('Custom sensitive words') : row.name}
          </p>
          {row.source_url && (
            <a
              href={row.source_url}
              target='_blank'
              rel='noreferrer'
              className='text-muted-foreground block truncate text-xs'
            >
              {row.source_url}
            </a>
          )}
          {row.content_hash && (
            <p className='text-muted-foreground text-xs'>
              {t('Version')}: {row.content_hash.slice(0, 12)}
            </p>
          )}
        </div>
      ),
    },
    {
      id: 'status',
      header: t('Status'),
      cell: (row) => (
        <div className='max-w-xs space-y-1'>
          <Badge
            variant={row.status === 'failed' ? 'destructive' : 'secondary'}
          >
            {promptWordlistStatus(row.status, t)}
          </Badge>
          <p className='text-xs'>
            {t('{{count}} words', { count: row.word_count })}
          </p>
          {row.last_success_at > 0 && (
            <p className='text-muted-foreground text-xs'>
              {new Date(row.last_success_at * 1000).toLocaleString()}
            </p>
          )}
          {row.last_error && (
            <p className='text-destructive text-xs'>
              {promptWordlistError(row.last_error, t)}{' '}
              {row.word_count > 0
                ? t('The previous successful version is retained.')
                : ''}
            </p>
          )}
        </div>
      ),
    },
    {
      id: 'scopes',
      header: t('Apply to'),
      cell: (row) => (
        <p className='max-w-xs text-xs whitespace-normal'>
          {row.scopes
            .map((scope) => promptAuditScopeLabel(scope, t))
            .join(' · ') || t('Not assigned')}
        </p>
      ),
    },
    {
      id: 'action',
      header: t('Match action'),
      cell: (row) => (
        <NativeSelect
          className='min-w-max'
          aria-label={`${t('Match action')}: ${row.name}`}
          value={row.action}
          disabled={update.isPending}
          onChange={(event) =>
            update.mutate({
              id: row.id,
              action: event.target.value as PromptWordlist['action'],
            })
          }
        >
          <NativeSelectOption value='review'>
            {t('Model confirmation')}
          </NativeSelectOption>
          <NativeSelectOption value='block'>
            {t('Block immediately')}
          </NativeSelectOption>
        </NativeSelect>
      ),
    },
    {
      id: 'auto_update',
      header: t('Daily updates'),
      cell: (row) =>
        row.id === 'manual' ? (
          '—'
        ) : (
          <Switch
            aria-label={`${t('Daily updates')}: ${row.name}`}
            checked={row.auto_update}
            disabled={update.isPending}
            onCheckedChange={(auto_update) =>
              update.mutate({ id: row.id, auto_update })
            }
          />
        ),
    },
    {
      id: 'enabled',
      header: t('Enabled'),
      cell: (row) => (
        <Switch
          aria-label={`${t('Enabled')}: ${
            row.id === 'manual' ? t('Custom sensitive words') : row.name
          }`}
          checked={row.enabled}
          disabled={update.isPending}
          onCheckedChange={(enabled) => update.mutate({ id: row.id, enabled })}
        />
      ),
    },
    {
      id: 'actions',
      header: t('Actions'),
      cell: (row) =>
        row.id === 'manual' ? (
          <Button
            variant='outline'
            size='sm'
            onClick={() => setManualOpen(true)}
          >
            {t('Edit')}
          </Button>
        ) : (
          <div className='flex gap-2'>
            <Button
              variant='outline'
              size='sm'
              aria-label={`${t('Edit')}: ${row.name}`}
              onClick={() => setEditing(row)}
            >
              {t('Edit')}
            </Button>
            <Button
              variant='outline'
              size='sm'
              disabled={sync.isPending || row.status === 'updating'}
              onClick={() => sync.mutate(row.id)}
            >
              {t('Update now')}
            </Button>
            <Button
              variant='destructive'
              size='sm'
              onClick={() => setDeleting(row)}
            >
              {t('Delete')}
            </Button>
          </div>
        ),
    },
  ]
  const dialogs = (
    <>
      {importOpen && <WordlistImportDialog open onOpenChange={setImportOpen} />}
      {manualOpen && <ManualWordlistDialog open onOpenChange={setManualOpen} />}
      {editing && (
        <WordlistImportDialog
          open
          onOpenChange={(open) => {
            if (!open) setEditing(null)
          }}
          wordlist={editing}
        />
      )}
      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(open) => {
          if (!open) setDeleting(null)
        }}
        title={t('Delete sensitive words')}
        desc={t(
          'The sensitive-word source and its rule assignments will be removed. Content moderation records are kept.'
        )}
        confirmText={t('Delete')}
        destructive
        isLoading={remove.isPending}
        handleConfirm={() => {
          if (deleting) remove.mutate(deleting.id)
        }}
      />
    </>
  )

  const wordFilterEnabled = configQuery.data?.data?.word_filter_enabled ?? true

  const sourcesContent = (
    <div className='w-full space-y-4'>
      {props.layout === 'page' && configQuery.data?.data && (
        <SettingsControlGroup>
          <SettingsSwitchField
            controlId='wordlists-word-filter-enabled'
            label={t('Enable sensitive-word filtering')}
            description={t(
              'Sensitive words are managed with content moderation rules and sensitive-word sources.'
            )}
            checked={wordFilterEnabled}
            disabled={toggleWordFilter.isPending}
            onCheckedChange={(checked) => toggleWordFilter.mutate(checked)}
          />
        </SettingsControlGroup>
      )}
      {(props.layout === 'dialog' || props.layout === 'embedded') &&
        configQuery.data?.data &&
        !wordFilterEnabled && (
          <Alert>
            <AlertDescription>
              {t(
                'Sensitive-word filtering is currently disabled. Saved sensitive-word sources and scope assignments are preserved.'
              )}
            </AlertDescription>
          </Alert>
        )}
      <p className='text-muted-foreground text-sm'>
        {t(
          'Manage sensitive-word sources without loading their entries. Disable a source to stop all of its assignments; automatic updates pause while disabled.'
        )}
      </p>
      {query.isPending && <LoadingState />}
      {query.isError && (
        <ErrorState
          description={query.error.message}
          onRetry={() => void query.refetch()}
        />
      )}
      {query.isSuccess && (
        <StaticDataTable
          columns={columns}
          data={query.data}
          getRowKey={(row) => row.id}
        />
      )}
    </div>
  )

  if (props.layout === 'dialog' || props.layout === 'embedded') {
    return (
      <>
        {configQuery.data?.data && props.layout === 'embedded' ? (
          <div className='flex items-center justify-end gap-2'>
            <label className='flex items-center gap-2.5 text-sm'>
              <Switch
                aria-label={t('Enable sensitive-word filtering')}
                checked={wordFilterEnabled}
                disabled={toggleWordFilter.isPending}
                onCheckedChange={(checked) => toggleWordFilter.mutate(checked)}
              />
              {t('Enabled')}
            </label>
          </div>
        ) : (
          configQuery.data?.data && (
            <SettingsPageFooterStartPortal>
              <label className='flex items-center gap-2.5 text-sm'>
                <Switch
                  aria-label={t('Enable sensitive-word filtering')}
                  checked={wordFilterEnabled}
                  disabled={toggleWordFilter.isPending}
                  onCheckedChange={(checked) =>
                    toggleWordFilter.mutate(checked)
                  }
                />
                {t('Enabled')}
              </label>
            </SettingsPageFooterStartPortal>
          )
        )}
        <Tabs
          value={activeTab}
          onValueChange={(value) => setActiveTab(value as 'sources' | 'test')}
          className='w-full gap-4'
        >
          <div className='flex flex-wrap items-center justify-between gap-3'>
            <TabsList>
              <TabsTrigger value='sources' className='px-3'>
                <span>{t('Sensitive words')}</span>
                {query.data && query.data.length > 0 && (
                  <Badge variant='secondary' className='h-4 px-1.5 text-[11px]'>
                    {query.data.length}
                  </Badge>
                )}
              </TabsTrigger>
              <TabsTrigger value='test' className='px-3'>
                {t('Test inspection rules')}
              </TabsTrigger>
            </TabsList>
            {activeTab === 'sources' && (
              <Button size='sm' onClick={() => setImportOpen(true)}>
                <Plus aria-hidden='true' />
                {t('Import sensitive words')}
              </Button>
            )}
          </div>
          <TabsContent value='sources'>{sourcesContent}</TabsContent>
          <TabsContent value='test'>
            <WordlistTestCard embedded />
          </TabsContent>
        </Tabs>
        {dialogs}
      </>
    )
  }

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Sensitive words')}</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <Button onClick={() => setImportOpen(true)}>
          {t('Import sensitive words')}
        </Button>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <div className='w-full space-y-4'>
          {sourcesContent}
          <WordlistTestCard />
        </div>
        {dialogs}
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}

export function PromptWordlists() {
  return <PromptWordlistsView layout='page' />
}

export function PromptWordlistsDialogContent() {
  return <PromptWordlistsView layout='dialog' />
}

export function PromptWordlistsInlineContent() {
  return <PromptWordlistsView layout='embedded' />
}
