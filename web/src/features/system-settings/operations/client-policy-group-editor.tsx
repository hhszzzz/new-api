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

import { ClientMultiSelect } from '@/components/client-multi-select'
import { ClientPolicyIndicator } from '@/components/client-policy-indicator'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'

import { SettingsSwitchField } from '../components/settings-form-layout'
import type { Policy } from './client-policy-settings-model'

type Props = {
  availableGroups: string[]
  policies: Record<string, Policy>
  availableClients: string[]
  setGroupRestriction: (group: string, enabled: boolean) => void
  updateGroupPolicy: (group: string, policy: Policy) => void
}

export function ClientPolicyGroupEditor(props: Props) {
  const { t } = useTranslation()
  const {
    availableGroups,
    policies,
    availableClients,
    setGroupRestriction,
    updateGroupPolicy,
  } = props
  return (
    <div className='space-y-4 lg:col-span-2'>
      <div>
        <div className='text-sm font-medium'>{t('Group client policies')}</div>
        <div className='text-muted-foreground text-xs'>
          {t(
            'Allow lists reject unknown clients; deny lists allow unknown clients. Policies apply to both requested and routed execution groups.'
          )}{' '}
          {t('Turning off client restrictions does not disable the group.')}
        </div>
      </div>
      <div className='space-y-2'>
        {availableGroups.map((group) => {
          const policy = policies[group] ?? {
            mode: 'unrestricted' as const,
            clients: [],
          }
          const groupId = encodeURIComponent(group)
          return (
            <div
              key={group}
              data-testid={`client-policy-group-${groupId}`}
              className='grid gap-3 rounded-lg border p-3 md:grid-cols-[minmax(0,1fr)_minmax(12rem,auto)_minmax(0,2fr)] md:items-start'
            >
              <div className='flex min-w-0 items-center gap-2'>
                <span className='truncate font-medium'>{group}</span>
                <ClientPolicyIndicator policy={policy} />
              </div>
              <div className='min-w-0'>
                <SettingsSwitchField
                  controlId={`group-client-policy-enabled-${groupId}`}
                  label={t('Restrict clients')}
                  description={t(
                    'Turn on to allow only selected clients or block selected clients.'
                  )}
                  checked={policy.mode !== 'unrestricted'}
                  onCheckedChange={(enabled) =>
                    setGroupRestriction(group, enabled)
                  }
                  className='py-1'
                />
                {policy.mode !== 'unrestricted' && (
                  <ToggleGroup
                    value={[policy.mode]}
                    onValueChange={(values) => {
                      const nextMode = values.find(
                        (value) => value !== policy.mode
                      )
                      if (nextMode === 'allow' || nextMode === 'deny') {
                        updateGroupPolicy(group, {
                          ...policy,
                          mode: nextMode,
                        })
                      }
                    }}
                    variant='outline'
                    size='sm'
                    aria-label={t('Policy mode')}
                    className='w-full'
                  >
                    <ToggleGroupItem
                      value='allow'
                      className='min-w-0 flex-1 px-2 text-xs whitespace-normal'
                    >
                      {t('Allow only selected clients')}
                    </ToggleGroupItem>
                    <ToggleGroupItem
                      value='deny'
                      className='min-w-0 flex-1 px-2 text-xs whitespace-normal'
                    >
                      {t('Block selected clients')}
                    </ToggleGroupItem>
                  </ToggleGroup>
                )}
              </div>
              <div className='min-w-0 space-y-1'>
                <ClientMultiSelect
                  id={`group-client-policy-${groupId}`}
                  selected={policy.clients}
                  availableClients={availableClients}
                  disabled={policy.mode === 'unrestricted'}
                  onChange={(clients) =>
                    updateGroupPolicy(group, { ...policy, clients })
                  }
                />
                {policy.mode === 'allow' && policy.clients.length === 0 && (
                  <p className='text-destructive text-xs'>
                    {t(
                      'No clients selected; an allow list blocks every client.'
                    )}
                  </p>
                )}
              </div>
            </div>
          )
        })}
      </div>
    </div>
  )
}
