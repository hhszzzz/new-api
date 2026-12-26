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
import { Save } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/switch'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import {
  SettingsPageFooterStartPortal,
  SettingsPageFormActions,
} from '@/features/system-settings/components/settings-page-context'

import { AdvancedLimitsSection } from './components/advanced-limits-section'
import { AuditModelsSection } from './components/audit-models-section'
import { EnforcementSection } from './components/enforcement-section'
import { PromptAuditNavigation } from './components/prompt-audit-navigation'
import { ScopePoliciesSection } from './components/scope-policies-section'
import { defaultPromptScopePolicies } from './scopes'
import {
  usePromptAuditSettingsFormState,
  type PromptAuditSettingsFormProps,
} from './settings-form-state'

export function PromptAuditSettingsForm(props: PromptAuditSettingsFormProps) {
  const { t } = useTranslation()
  const { initialConfig, categories, layout = 'page' } = props
  const state = usePromptAuditSettingsFormState(props)
  const {
    config,
    endpoints,
    persistedEndpointIDs,
    groups,
    librariesQuery,
    modelAuditEnabled,
    pendingTestID,
    saveButtonDisabled,
    saveMutation,
    testMutation,
    addEndpoint,
    handleToggleModelAudit,
    moveEndpoint,
    removeEndpoint,
    updateConfig,
    updateEndpoint,
  } = state

  if (layout === 'dialog' || layout === 'embedded') {
    return (
      <>
        {layout === 'embedded' && (
          <div className='flex justify-end'>
            <Button
              type='button'
              disabled={saveButtonDisabled}
              onClick={() => saveMutation.mutate()}
            >
              <Save className='size-4' />
              {saveMutation.isPending ? t('Saving...') : t('Save settings')}
            </Button>
          </div>
        )}
        {layout === 'embedded' ? (
          <label className='flex items-center gap-2.5 text-sm'>
            <Switch
              aria-label={t('Enable {{name}}', {
                name: t('Content moderation'),
              })}
              checked={modelAuditEnabled}
              disabled={saveMutation.isPending}
              onCheckedChange={handleToggleModelAudit}
            />
            {t('Enabled')}
          </label>
        ) : (
          <SettingsPageFooterStartPortal>
            <label className='flex items-center gap-2.5 text-sm'>
              <Switch
                aria-label={t('Enable {{name}}', {
                  name: t('Content moderation'),
                })}
                checked={modelAuditEnabled}
                disabled={saveMutation.isPending}
                onCheckedChange={handleToggleModelAudit}
              />
              {t('Enabled')}
            </label>
          </SettingsPageFooterStartPortal>
        )}
        <SettingsPageFormActions
          onSave={() => saveMutation.mutate()}
          isSaving={saveMutation.isPending}
          isSaveDisabled={saveButtonDisabled}
        />
        <Tabs defaultValue='enforcement' className='w-full gap-4'>
          <TabsList className='flex-wrap'>
            <TabsTrigger value='enforcement' className='px-3'>
              {t('Enforcement policy')}
            </TabsTrigger>
            <TabsTrigger value='models' className='px-3'>
              <span>{t('Audit models')}</span>
              {endpoints.length > 0 && (
                <Badge variant='secondary' className='h-4 px-1.5 text-[11px]'>
                  {endpoints.length}
                </Badge>
              )}
            </TabsTrigger>
            <TabsTrigger value='scopes' className='px-3'>
              {t('Inspection rules by source')}
            </TabsTrigger>
            <TabsTrigger value='advanced' className='px-3'>
              {t('Advanced parameters')}
            </TabsTrigger>
          </TabsList>
          <TabsContent value='enforcement'>
            <EnforcementSection
              config={config}
              categories={categories}
              groups={groups}
              onChange={updateConfig}
            />
          </TabsContent>
          <TabsContent value='models'>
            <AuditModelsSection
              endpoints={endpoints}
              persistedEndpointIDs={persistedEndpointIDs}
              pendingTestID={pendingTestID}
              hideTitle
              onAdd={addEndpoint}
              onChange={updateEndpoint}
              onMove={moveEndpoint}
              onRemove={removeEndpoint}
              onTest={(endpoint) => testMutation.mutate(endpoint.id)}
            />
          </TabsContent>
          <TabsContent value='scopes'>
            <div className='flex w-full flex-col gap-4'>
              {librariesQuery.isPending && <LoadingState />}
              {librariesQuery.isError && (
                <ErrorState
                  description={librariesQuery.error.message}
                  onRetry={() => void librariesQuery.refetch()}
                />
              )}
              {librariesQuery.isSuccess && (
                <ScopePoliciesSection
                  policies={
                    config.scope_policies ?? defaultPromptScopePolicies()
                  }
                  libraries={librariesQuery.data}
                  wordFilterEnabled={initialConfig.word_filter_enabled ?? true}
                  hideWordFilterToggle
                  onChange={(scope_policies) =>
                    updateConfig({ scope_policies })
                  }
                  onWordFilterChange={(word_filter_enabled) =>
                    updateConfig({ word_filter_enabled })
                  }
                />
              )}
            </div>
          </TabsContent>
          <TabsContent value='advanced'>
            <AdvancedLimitsSection
              config={config}
              onChange={updateConfig}
              collapsible={false}
            />
          </TabsContent>
        </Tabs>
      </>
    )
  }

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        {t('Content moderation settings')}
      </SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <Button
          disabled={saveButtonDisabled}
          onClick={() => saveMutation.mutate()}
        >
          <Save className='size-4' />
          {saveMutation.isPending ? t('Saving...') : t('Save settings')}
        </Button>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <div className='flex w-full flex-col gap-6'>
          <PromptAuditNavigation />
          {librariesQuery.isPending && <LoadingState />}
          {librariesQuery.isError && (
            <ErrorState
              description={librariesQuery.error.message}
              onRetry={() => void librariesQuery.refetch()}
            />
          )}

          <EnforcementSection
            config={config}
            categories={categories}
            groups={groups}
            onChange={updateConfig}
          />

          <AuditModelsSection
            endpoints={endpoints}
            persistedEndpointIDs={persistedEndpointIDs}
            pendingTestID={pendingTestID}
            onAdd={addEndpoint}
            onChange={updateEndpoint}
            onMove={moveEndpoint}
            onRemove={removeEndpoint}
            onTest={(endpoint) => testMutation.mutate(endpoint.id)}
          />

          {librariesQuery.isSuccess && (
            <ScopePoliciesSection
              policies={config.scope_policies ?? defaultPromptScopePolicies()}
              libraries={librariesQuery.data}
              wordFilterEnabled={config.word_filter_enabled ?? true}
              onChange={(scope_policies) => updateConfig({ scope_policies })}
              onWordFilterChange={(word_filter_enabled) =>
                updateConfig({ word_filter_enabled })
              }
            />
          )}

          <AdvancedLimitsSection config={config} onChange={updateConfig} />
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
