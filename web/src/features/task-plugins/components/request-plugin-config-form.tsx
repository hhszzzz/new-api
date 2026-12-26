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
import { Wand2 } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import type { NativeRequestPluginSettings } from '@/features/channels/api'
import { ParamOverrideEditorDialog } from '@/features/channels/components/dialogs/param-override-editor-dialog'
import { PromptAuditSettingsInlineContent } from '@/features/content-moderation/settings'
import { PromptWordlistsInlineContent } from '@/features/content-moderation/wordlists'
import { DistributionRiskSettingsInlineContent } from '@/features/distribution-risk/settings-section'
import { useSystemOptions } from '@/features/system-settings/hooks/use-system-options'
import { ProtocolSettingsCard } from '@/features/system-settings/models/protocol-settings-card'
import { ClientPolicySettingsSection } from '@/features/system-settings/operations/client-policy-settings-section'
import { resolveLocalizedText } from '@/lib/localized-text'

import {
  requestPluginFieldKind,
  requestPluginFieldVisible,
  type RequestPluginConfigDraft,
  type RequestPluginConfigRow,
  type RequestPluginFieldError,
} from '../lib/request-plugins'
import type { RequestPluginConfigSchema } from '../types'
import { RequestPluginConfigField } from './request-plugin-config-field'
import { RequestPluginConfigModelValues } from './request-plugin-config-model-values'
import { RequestPluginConfigRows } from './request-plugin-config-rows'

type RequestPluginConfigFormProps = {
  pluginKey: string
  nativeSettings?: NativeRequestPluginSettings | null
  schema?: RequestPluginConfigSchema
  draft: RequestPluginConfigDraft
  /** Every problem in the draft, keyed as fromRequestPluginConfigDraft does. */
  errors: Record<string, RequestPluginFieldError>
  /** Before a save is tried, only fields already edited show their problem. */
  showAllErrors?: boolean
  disabled?: boolean
  /** The models a value-per-model field offers. */
  models?: string[]
  onChange: (draft: RequestPluginConfigDraft) => void
}

function NativeRequestSettingsLink(props: {
  target: NativeRequestPluginSettings['target']
  className: string
  label: string
}) {
  switch (props.target) {
    case 'protocols':
      return (
        <Link
          to='/system-settings/models/$section'
          params={{ section: 'protocols' }}
          className={props.className}
        >
          {props.label}
        </Link>
      )
    case 'client-policy':
      return (
        <Link
          to='/system-settings/security/$section'
          params={{ section: 'client-policy' }}
          className={props.className}
        >
          {props.label}
        </Link>
      )
    case 'prompt-audit':
      return (
        <Link to='/content-moderation/settings' className={props.className}>
          {props.label}
        </Link>
      )
    case 'prompt-wordlists':
      return (
        <Link to='/sensitive-words' className={props.className}>
          {props.label}
        </Link>
      )
    case 'distribution-risk':
      return (
        <Link to='/distribution-risk/settings' className={props.className}>
          {props.label}
        </Link>
      )
    default: {
      const unhandledTarget: never = props.target
      return unhandledTarget
    }
  }
}

function NativeSettingsContent(props: {
  target: NativeRequestPluginSettings['target']
}) {
  if (props.target === 'prompt-audit') {
    return <PromptAuditSettingsInlineContent />
  }
  if (props.target === 'prompt-wordlists') {
    return <PromptWordlistsInlineContent />
  }
  if (props.target === 'distribution-risk') {
    return <DistributionRiskSettingsInlineContent />
  }
  return <SystemNativeSettingsContent target={props.target} />
}

function SystemNativeSettingsContent(props: {
  target: Extract<
    NativeRequestPluginSettings['target'],
    'protocols' | 'client-policy'
  >
}) {
  const options = useSystemOptions({ errorToast: false })
  if (options.isPending) {
    return <LoadingState />
  }
  if (options.isError) {
    return (
      <ErrorState
        description={options.error.message}
        onRetry={() => void options.refetch()}
      />
    )
  }
  const values = Object.fromEntries(
    (options.data?.data ?? []).map((option) => [option.key, option.value])
  )
  if (props.target === 'protocols') {
    return (
      <ProtocolSettingsCard
        value={values['global.protocol_policy'] || '{"version":1}'}
        embedded
      />
    )
  }
  return (
    <ClientPolicySettingsSection
      embedded
      defaultValues={{
        'client_policy_setting.enabled':
          values['client_policy_setting.enabled'] || 'false',
        'client_policy_setting.rules':
          values['client_policy_setting.rules'] || '[]',
        'client_policy_setting.group_policies':
          values['client_policy_setting.group_policies'] || '{}',
      }}
    />
  )
}

/** The config form of an instance, generated from the plugin's configSchema. */
export function RequestPluginConfigForm(props: RequestPluginConfigFormProps) {
  const { t, i18n } = useTranslation()
  const [visualField, setVisualField] = useState<string | null>(null)
  const [touched, setTouched] = useState<ReadonlySet<string>>(new Set())
  const properties = props.schema?.properties ?? {}
  const entries = Object.entries(properties)
  const hostSettingsNotice = props.nativeSettings && (
    <div className='space-y-3 px-4 py-3.5'>
      <div className='flex flex-wrap items-center justify-between gap-3'>
        <p className='text-muted-foreground min-w-0 flex-1 text-sm'>
          {resolveLocalizedText(
            props.nativeSettings.description,
            i18n.language
          )}
        </p>
        <NativeRequestSettingsLink
          target={props.nativeSettings.target}
          className='text-primary text-sm font-medium underline-offset-4 hover:underline'
          label={t('Configure')}
        />
      </div>
      <NativeSettingsContent target={props.nativeSettings.target} />
    </div>
  )
  if (entries.length === 0) {
    return (
      <div className='rounded-xl border'>
        {hostSettingsNotice ?? (
          <p className='text-muted-foreground p-4 text-sm'>
            {t('This plugin has no settings.')}
          </p>
        )}
      </div>
    )
  }
  const required = new Set(props.schema?.required ?? [])
  const errorFor = (path: string) =>
    props.showAllErrors || touched.has(path) ? props.errors[path] : undefined
  const update = (name: string, value: unknown, path = name) => {
    setTouched((current) => new Set(current).add(path))
    props.onChange({ ...props.draft, [name]: value })
  }

  return (
    <div className='divide-y rounded-xl border'>
      {hostSettingsNotice && (
        <div className='bg-muted/40'>{hostSettingsNotice}</div>
      )}
      {entries.map(([name, field]) => {
        // A hidden field keeps its value for when it shows again.
        if (!requestPluginFieldVisible(field, properties, props.draft)) {
          return null
        }
        const id = `request-plugin-config-${name}`
        const kind = requestPluginFieldKind(field)
        if (kind === 'modelValues') {
          return (
            <RequestPluginConfigModelValues
              key={name}
              className='px-4 py-3.5'
              id={id}
              name={name}
              field={field}
              rows={(props.draft[name] as RequestPluginConfigRow[]) ?? []}
              models={props.models}
              disabled={props.disabled}
              errorFor={errorFor}
              onChange={(rows, path) => update(name, rows, path)}
            />
          )
        }
        if (kind === 'rows') {
          return (
            <RequestPluginConfigRows
              key={name}
              className='px-4 py-3.5'
              id={id}
              name={name}
              field={field}
              rows={(props.draft[name] as RequestPluginConfigRow[]) ?? []}
              disabled={props.disabled}
              errorFor={errorFor}
              onChange={(rows, path) => update(name, rows, path)}
            />
          )
        }
        return (
          <div key={name} className='px-4 py-3.5'>
            <RequestPluginConfigField
              id={id}
              name={name}
              field={field}
              value={props.draft[name]}
              required={required.has(name)}
              error={errorFor(name)}
              disabled={props.disabled}
              onChange={(value) => update(name, value)}
              action={
                props.pluginKey === 'param-override' &&
                name === 'override' && (
                  <Button
                    type='button'
                    variant='outline'
                    size='sm'
                    disabled={props.disabled}
                    onClick={() => setVisualField(name)}
                  >
                    <Wand2 aria-hidden='true' />
                    {t('Visual edit')}
                  </Button>
                )
              }
            />
          </div>
        )
      })}
      {visualField && (
        <ParamOverrideEditorDialog
          open
          value={
            typeof props.draft[visualField] === 'string'
              ? (props.draft[visualField] as string)
              : ''
          }
          onOpenChange={(open) => {
            if (!open) setVisualField(null)
          }}
          onSave={(next) => update(visualField, next)}
        />
      )}
    </div>
  )
}
