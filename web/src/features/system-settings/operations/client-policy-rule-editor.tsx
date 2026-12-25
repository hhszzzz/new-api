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
import type { Dispatch, SetStateAction } from 'react'
import { useTranslation } from 'react-i18next'

import { MultiSelect, type Option } from '@/components/multi-select'
import { Button } from '@/components/ui/button'
import { Combobox } from '@/components/ui/combobox'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  CLIENT_MATCH_MODE_LABEL_KEYS,
  CLIENT_MATCH_SOURCE_LABEL_KEYS,
} from '@/lib/client-policy'

import {
  createDraftId,
  SAFE_HEADER_OPTIONS,
  type Match,
  type Rule,
} from './client-policy-settings-model'

type Props = {
  rules: Rule[]
  rulePickerOptions: Option[]
  selectedRuleValues: string[]
  updateSelectedRules: (values: string[]) => void
  updateRule: (ruleIndex: number, patch: Partial<Rule>) => void
  updateMatch: (
    ruleIndex: number,
    matchIndex: number,
    patch: Partial<Match>
  ) => void
  editRules: Dispatch<SetStateAction<Rule[]>>
}

export function ClientPolicyRuleEditor(props: Props) {
  const { t } = useTranslation()
  const {
    rules,
    rulePickerOptions,
    selectedRuleValues,
    updateSelectedRules,
    updateRule,
    updateMatch,
    editRules,
  } = props
  return (
    <div className='space-y-4 lg:col-span-2'>
      <div className='space-y-2'>
        <div>
          <div className='text-sm font-medium'>
            {t('Custom client identification rules')}
          </div>
          <div className='text-muted-foreground text-xs'>
            {t(
              'All matches in a rule must match. Use exact or prefix matching on a path, User-Agent, or safe header.'
            )}
          </div>
        </div>
        <MultiSelect
          options={rulePickerOptions}
          selected={selectedRuleValues}
          onChange={updateSelectedRules}
          placeholder={t('Select clients or add custom names')}
          allowCreate
          createLabel='Add custom client "{{value}}"'
          maxVisibleChips={8}
        />
      </div>
      {rules.map((rule, ruleIndex) => (
        <div key={rule.draftId} className='space-y-3 rounded-lg border p-3'>
          <div className='flex gap-2'>
            <Input
              value={rule.name}
              placeholder={t('Client name')}
              onChange={(event) =>
                updateRule(ruleIndex, { name: event.target.value })
              }
            />
            <Button
              type='button'
              variant='ghost'
              onClick={() =>
                editRules((current) =>
                  current.filter((_, index) => index !== ruleIndex)
                )
              }
            >
              {t('Remove')}
            </Button>
          </div>
          {rule.matches.map((match, matchIndex) => (
            <div
              key={match.draftId}
              className='grid gap-2 md:grid-cols-[10rem_8rem_minmax(0,1fr)_auto]'
            >
              <Select
                value={match.source}
                onValueChange={(value) =>
                  updateMatch(ruleIndex, matchIndex, {
                    source: value as Match['source'],
                  })
                }
              >
                <SelectTrigger>
                  <SelectValue>
                    {t(CLIENT_MATCH_SOURCE_LABEL_KEYS[match.source])}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value='path'>{t('Path')}</SelectItem>
                    <SelectItem value='user_agent'>
                      {t('User-Agent')}
                    </SelectItem>
                    <SelectItem value='header'>{t('Safe header')}</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
              <Select
                value={match.mode}
                onValueChange={(value) =>
                  updateMatch(ruleIndex, matchIndex, {
                    mode: value as Match['mode'],
                  })
                }
              >
                <SelectTrigger>
                  <SelectValue>
                    {t(CLIENT_MATCH_MODE_LABEL_KEYS[match.mode])}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value='prefix'>{t('Prefix')}</SelectItem>
                    <SelectItem value='exact'>{t('Exact')}</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
              {match.source === 'header' ? (
                <div className='flex gap-2'>
                  <Combobox
                    options={SAFE_HEADER_OPTIONS}
                    value={match.header ?? ''}
                    onValueChange={(value) =>
                      updateMatch(ruleIndex, matchIndex, {
                        header: value ?? '',
                      })
                    }
                    placeholder={t('Header name')}
                    searchPlaceholder={t('Header name')}
                    emptyText={t('No matching items')}
                    allowCustomValue
                  />
                  <Input
                    value={match.value}
                    placeholder={t('Value')}
                    onChange={(event) =>
                      updateMatch(ruleIndex, matchIndex, {
                        value: event.target.value,
                      })
                    }
                  />
                </div>
              ) : (
                <Input
                  value={match.value}
                  placeholder={t('Match value')}
                  onChange={(event) =>
                    updateMatch(ruleIndex, matchIndex, {
                      value: event.target.value,
                    })
                  }
                />
              )}
              <Button
                type='button'
                variant='ghost'
                onClick={() =>
                  updateRule(ruleIndex, {
                    matches: rule.matches.filter(
                      (_, index) => index !== matchIndex
                    ),
                  })
                }
              >
                {t('Remove')}
              </Button>
            </div>
          ))}
          <Button
            type='button'
            variant='ghost'
            size='sm'
            onClick={() =>
              updateRule(ruleIndex, {
                matches: [
                  ...rule.matches,
                  {
                    draftId: createDraftId(),
                    source: 'user_agent',
                    mode: 'prefix',
                    value: '',
                  },
                ],
              })
            }
          >
            {t('Add match')}
          </Button>
        </div>
      ))}
    </div>
  )
}
