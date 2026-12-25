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
import { useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import type { Option } from '@/components/multi-select'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { getGroups } from '@/features/users/api'

import { updateClientPolicyOptions } from '../api'
import { SettingsForm } from '../components/settings-form-layout'
import {
  SettingsPageFooterStartPortal,
  SettingsPageFormActions,
  useSettingsPageDialog,
} from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { ClientPolicyEditorTabs } from './client-policy-editor-tabs'
import { ClientPolicyGlobalControl } from './client-policy-global-control'
import { ClientPolicyGroupEditor } from './client-policy-group-editor'
import { ClientPolicyRuleEditor } from './client-policy-rule-editor'
import {
  createDraftId,
  parsePolicies,
  parseRules,
  uniqueRuleName,
  PRESET_VALUE_PREFIX,
  RULE_TEMPLATES,
  RULE_VALUE_PREFIX,
  type Match,
  type Policy,
  type RestrictedPolicyMode,
  type Rule,
} from './client-policy-settings-model'

type Props = {
  defaultValues: {
    'client_policy_setting.enabled'?: string
    'client_policy_setting.rules': string
    'client_policy_setting.group_policies': string
  }
  layout?: 'stacked' | 'tabs'
  embedded?: boolean
}

export function ClientPolicySettingsSection(props: Props) {
  const { t } = useTranslation()
  const { isDialog, onSaveSuccess } = useSettingsPageDialog()
  const inline = props.embedded || isDialog
  const queryClient = useQueryClient()
  const editRevisionRef = useRef(0)
  const synchronizedRevisionRef = useRef(0)
  const submittedRevisionRef = useRef(0)
  const clientPolicyMutation = useMutation({
    mutationFn: updateClientPolicyOptions,
    onSuccess: (response) => {
      if (!response.success) {
        toast.error(response.message || t('Failed to update setting'))
        return
      }
      if (editRevisionRef.current === submittedRevisionRef.current) {
        synchronizedRevisionRef.current = submittedRevisionRef.current
      }
      queryClient.invalidateQueries({ queryKey: ['system-options'] })
      toast.success(t('Setting updated successfully'))
      onSaveSuccess?.()
    },
    onError: (error: Error) => {
      toast.error(error.message || t('Failed to update setting'))
    },
  })
  const rawEnabled = props.defaultValues['client_policy_setting.enabled']
  const parsedEnabled = rawEnabled !== 'false'
  const rawRules = props.defaultValues['client_policy_setting.rules']
  const rawPolicies =
    props.defaultValues['client_policy_setting.group_policies']
  const parsedRules = useMemo(() => parseRules(rawRules), [rawRules])
  const parsedPolicies = useMemo(
    () => parsePolicies(rawPolicies),
    [rawPolicies]
  )
  const [enabled, setEnabled] = useState<boolean>(parsedEnabled)
  const [rules, setRules] = useState<Rule[]>(parsedRules)
  const [policies, setPolicies] =
    useState<Record<string, Policy>>(parsedPolicies)
  const groupsQuery = useQuery({ queryKey: ['groups'], queryFn: getGroups })

  useEffect(() => {
    if (editRevisionRef.current !== synchronizedRevisionRef.current) return
    setEnabled(parsedEnabled)
    setRules(parsedRules)
    setPolicies(parsedPolicies)
  }, [parsedEnabled, parsedPolicies, parsedRules])

  const editEnabled = (nextEnabled: boolean) => {
    editRevisionRef.current += 1
    setEnabled(nextEnabled)
  }
  const editRules: typeof setRules = (updater) => {
    editRevisionRef.current += 1
    setRules(updater)
  }
  const editPolicies: typeof setPolicies = (updater) => {
    editRevisionRef.current += 1
    setPolicies(updater)
  }
  const previousPolicyModesRef = useRef<Record<string, RestrictedPolicyMode>>(
    {}
  )

  useEffect(() => {
    for (const [group, policy] of Object.entries(parsedPolicies)) {
      if (policy.mode === 'allow' || policy.mode === 'deny') {
        previousPolicyModesRef.current[group] = policy.mode
      }
    }
  }, [parsedPolicies])

  const updateGroupPolicy = (group: string, policy: Policy) => {
    if (policy.mode === 'allow' || policy.mode === 'deny') {
      previousPolicyModesRef.current[group] = policy.mode
    }
    editPolicies((current) => ({ ...current, [group]: policy }))
  }

  const setGroupRestriction = (group: string, enabled: boolean) => {
    const policy = policies[group] ?? { mode: 'unrestricted', clients: [] }
    if (enabled) {
      updateGroupPolicy(group, {
        ...policy,
        mode: previousPolicyModesRef.current[group] ?? 'deny',
      })
      return
    }
    updateGroupPolicy(group, { ...policy, mode: 'unrestricted' })
  }

  const availableGroups = useMemo(() => {
    const configuredGroups = groupsQuery.data?.data ?? []
    return [...new Set([...configuredGroups, ...Object.keys(policies)])]
      .filter(Boolean)
      .sort()
  }, [groupsQuery.data?.data, policies])
  const availableClients = useMemo(
    () => rules.map((rule) => rule.name).filter(Boolean),
    [rules]
  )

  const updateRule = (ruleIndex: number, patch: Partial<Rule>) => {
    editRules((current) =>
      current.map((rule, index) =>
        index === ruleIndex ? { ...rule, ...patch } : rule
      )
    )
  }

  const updateMatch = (
    ruleIndex: number,
    matchIndex: number,
    patch: Partial<Match>
  ) => {
    editRules((current) =>
      current.map((rule, index) => {
        if (index !== ruleIndex) return rule
        return {
          ...rule,
          matches: rule.matches.map((match, itemIndex) =>
            itemIndex === matchIndex ? { ...match, ...patch } : match
          ),
        }
      })
    )
  }

  const selectedRuleValues = rules.map(
    (rule) => `${RULE_VALUE_PREFIX}${rule.draftId}`
  )
  const rulePickerOptions = useMemo<Option[]>(
    () => [
      ...RULE_TEMPLATES.map((template) => ({
        label: template.label,
        value: `${PRESET_VALUE_PREFIX}${template.id}`,
      })),
      ...rules.map((rule) => ({
        label: rule.name || t('Client name'),
        value: `${RULE_VALUE_PREFIX}${rule.draftId}`,
      })),
    ],
    [rules, t]
  )

  const updateSelectedRules = (values: string[]) => {
    editRules((current) => {
      const currentByValue = new Map(
        current.map((rule) => [`${RULE_VALUE_PREFIX}${rule.draftId}`, rule])
      )
      const selectedValues = new Set(values)
      const next = current.filter((rule) =>
        selectedValues.has(`${RULE_VALUE_PREFIX}${rule.draftId}`)
      )

      for (const value of values) {
        if (currentByValue.has(value)) continue

        const template = value.startsWith(PRESET_VALUE_PREFIX)
          ? RULE_TEMPLATES.find(
              (item) => item.id === value.slice(PRESET_VALUE_PREFIX.length)
            )
          : undefined
        if (template) {
          next.push({
            draftId: createDraftId(),
            name: uniqueRuleName(template.name, next),
            matches: [{ ...template.match, draftId: createDraftId() }],
          })
          continue
        }

        const name = uniqueRuleName(value, next)
        next.push({
          draftId: createDraftId(),
          name,
          matches: [
            {
              draftId: createDraftId(),
              source: 'user_agent',
              mode: 'prefix',
              value: name,
            },
          ],
        })
      }

      return next
    })
  }

  const onSubmit = () => {
    const hasIncompleteRule = rules.some(
      (rule) =>
        !rule.name.trim() ||
        rule.matches.length === 0 ||
        rule.matches.some(
          (match) =>
            !match.value.trim() ||
            (match.source === 'header' && !match.header?.trim())
        )
    )
    if (hasIncompleteRule) {
      toast.error(t('Complete every client rule match before saving.'))
      return
    }

    const cleanRules = rules.map((rule) => ({
      name: rule.name.trim(),
      matches: rule.matches.map((match) => ({
        source: match.source,
        header: match.header?.trim().toLowerCase(),
        mode: match.mode,
        value: match.value.trim(),
      })),
    }))
    const cleanPolicies: Record<string, Policy> = {}
    for (const [group, policy] of Object.entries(policies)) {
      const normalizedGroup = group.trim()
      if (!normalizedGroup) continue
      const clients = [
        ...new Set(
          policy.clients
            .map((client) => client.trim().toLowerCase())
            .filter(Boolean)
        ),
      ]
      if (policy.mode === 'unrestricted' && clients.length === 0) continue
      cleanPolicies[normalizedGroup] = {
        mode: policy.mode,
        clients,
      }
    }
    if (clientPolicyMutation.isPending) return
    submittedRevisionRef.current = editRevisionRef.current
    clientPolicyMutation.mutate({
      enabled,
      rules: cleanRules,
      group_policies: cleanPolicies,
    })
  }

  const restrictedGroupCount = Object.values(policies).filter(
    (policy) => policy.mode !== 'unrestricted'
  ).length

  const rulesBlock = (
    <ClientPolicyRuleEditor
      rules={rules}
      rulePickerOptions={rulePickerOptions}
      selectedRuleValues={selectedRuleValues}
      updateSelectedRules={updateSelectedRules}
      updateRule={updateRule}
      updateMatch={updateMatch}
      editRules={editRules}
    />
  )

  const groupPoliciesBlock = (
    <ClientPolicyGroupEditor
      availableGroups={availableGroups}
      policies={policies}
      availableClients={availableClients}
      setGroupRestriction={setGroupRestriction}
      updateGroupPolicy={updateGroupPolicy}
    />
  )

  return (
    <SettingsSection title={t('Client Policies')}>
      {props.embedded && (
        <div className='flex items-center justify-end gap-3'>
          <ClientPolicyGlobalControl
            variant='compact'
            enabled={enabled}
            disabled={clientPolicyMutation.isPending}
            onCheckedChange={editEnabled}
          />
          <Button
            type='button'
            size='sm'
            disabled={clientPolicyMutation.isPending}
            onClick={onSubmit}
          >
            {clientPolicyMutation.isPending
              ? t('Saving...')
              : t('Save settings')}
          </Button>
        </div>
      )}
      <Alert>
        <AlertDescription>
          {isDialog && !enabled
            ? t(
                'Client policies are currently disabled. Saved rules and group policies are kept until you re-enable them.'
              )
            : t(
                'Client detection is a spoofable policy signal, not authentication. With no policy configured, existing behavior is unchanged.'
              )}
        </AlertDescription>
      </Alert>
      {props.embedded ? (
        <div>
          {props.layout === 'tabs' ? (
            <ClientPolicyEditorTabs
              groups={groupPoliciesBlock}
              rules={rulesBlock}
            />
          ) : (
            <>
              {rulesBlock}
              {groupPoliciesBlock}
            </>
          )}
        </div>
      ) : (
        <SettingsForm
          onSubmit={(event) => {
            event.preventDefault()
            onSubmit()
          }}
        >
          {inline && !props.embedded && (
            <SettingsPageFooterStartPortal>
              <ClientPolicyGlobalControl
                variant='compact'
                enabled={enabled}
                disabled={clientPolicyMutation.isPending}
                onCheckedChange={editEnabled}
              />
            </SettingsPageFooterStartPortal>
          )}
          <SettingsPageFormActions
            onSave={onSubmit}
            isSaving={clientPolicyMutation.isPending}
          />
          {!inline && (
            <ClientPolicyGlobalControl
              variant='field'
              enabled={enabled}
              onCheckedChange={editEnabled}
            />
          )}
          {props.layout === 'tabs' ? (
            <ClientPolicyEditorTabs
              groups={groupPoliciesBlock}
              rules={rulesBlock}
              restrictedGroupCount={restrictedGroupCount}
              ruleCount={rules.length}
              showCounts
            />
          ) : (
            <>
              {rulesBlock}
              {groupPoliciesBlock}
            </>
          )}
        </SettingsForm>
      )}
    </SettingsSection>
  )
}
