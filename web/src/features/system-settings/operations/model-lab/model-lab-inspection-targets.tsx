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
import { Loader2, Plus, Save, Trash2 } from 'lucide-react'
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
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'

import {
  ENDPOINT_TYPE_OPTIONS,
  splitCSV,
  createEmptyTarget,
} from './model-lab-settings-utils'
import type { ModelLabSettingsEditor } from './use-model-lab-settings'

export function ModelLabInspectionTargets(props: {
  editor: Pick<
    ModelLabSettingsEditor,
    | 'updateDraft'
    | 'setTargetRowKeys'
    | 'setTargetVisibleGroupsText'
    | 'draft'
    | 'targetRowKeys'
    | 'targetVisibleGroupsText'
    | 'isDirty'
    | 'saveSettingsMutation'
    | 'handleSaveSettings'
  >
}) {
  const { t } = useTranslation()
  return (
    <Card>
      <CardHeader>
        <div className='flex items-center justify-between gap-2'>
          <div>
            <CardTitle className='text-base'>
              {t('Site Inspection Targets')}
            </CardTitle>
            <CardDescription>
              {t(
                'Models and channels inspected on schedule or manually to populate the public board.'
              )}
            </CardDescription>
          </div>
          <Button
            type='button'
            size='sm'
            variant='outline'
            onClick={() => {
              const targetID = `target-${crypto.randomUUID()}`
              props.editor.updateDraft((prev) => ({
                ...prev,
                inspection_targets: [
                  ...(prev.inspection_targets ?? []),
                  createEmptyTarget(targetID),
                ],
              }))
              props.editor.setTargetRowKeys((prev) => [...prev, targetID])
              props.editor.setTargetVisibleGroupsText((prev) => ({
                ...prev,
                [targetID]: '',
              }))
            }}
          >
            <Plus className='mr-1.5 size-4' />
            {t('Add Target')}
          </Button>
        </div>
      </CardHeader>
      <CardContent className='space-y-3'>
        {(props.editor.draft.inspection_targets ?? []).length === 0 ? (
          <p className='text-muted-foreground text-sm'>
            {t('No inspection targets configured yet.')}
          </p>
        ) : (
          (props.editor.draft.inspection_targets ?? []).map((target, idx) => (
            <div
              key={props.editor.targetRowKeys[idx] ?? target.public_id}
              className='space-y-3 rounded-lg border p-3'
            >
              <div className='grid gap-3 md:grid-cols-4'>
                <div className='space-y-1'>
                  <Label
                    className='text-xs'
                    htmlFor={`model-lab-target-${idx}-display-name`}
                  >
                    {t('Display Name')}
                  </Label>
                  <Input
                    id={`model-lab-target-${idx}-display-name`}
                    value={target.display_name}
                    placeholder='Claude Sonnet'
                    onChange={(e) =>
                      props.editor.updateDraft((prev) => {
                        const next = [...prev.inspection_targets]
                        next[idx] = {
                          ...next[idx],
                          display_name: e.target.value,
                        }
                        return { ...prev, inspection_targets: next }
                      })
                    }
                  />
                </div>
                <div className='space-y-1'>
                  <Label
                    className='text-xs'
                    htmlFor={`model-lab-target-${idx}-model`}
                  >
                    {t('Model ID')}
                  </Label>
                  <Input
                    id={`model-lab-target-${idx}-model`}
                    value={target.model}
                    placeholder='gpt-4o'
                    onChange={(e) =>
                      props.editor.updateDraft((prev) => {
                        const next = [...prev.inspection_targets]
                        next[idx] = { ...next[idx], model: e.target.value }
                        return { ...prev, inspection_targets: next }
                      })
                    }
                  />
                </div>
                <div className='space-y-1'>
                  <Label
                    className='text-xs'
                    htmlFor={`model-lab-target-${idx}-mode`}
                  >
                    {t('Mode')}
                  </Label>
                  <Select
                    value={target.mode}
                    onValueChange={(val) =>
                      props.editor.updateDraft((prev) => {
                        const next = [...prev.inspection_targets]
                        next[idx] = {
                          ...next[idx],
                          mode: val === 'channel' ? 'channel' : 'group',
                        }
                        return { ...prev, inspection_targets: next }
                      })
                    }
                  >
                    <SelectTrigger
                      id={`model-lab-target-${idx}-mode`}
                      className='w-full'
                    >
                      <SelectValue>
                        {target.mode === 'channel' ? t('Channel') : t('Group')}
                      </SelectValue>
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value='group'>{t('Group')}</SelectItem>
                      <SelectItem value='channel'>{t('Channel')}</SelectItem>
                    </SelectContent>
                  </Select>
                </div>
                <div className='space-y-1'>
                  <Label
                    className='text-xs'
                    htmlFor={`model-lab-target-${idx}-${target.mode === 'channel' ? 'channel-id' : 'group'}`}
                  >
                    {target.mode === 'channel' ? t('Channel ID') : t('Group')}
                  </Label>
                  {target.mode === 'channel' ? (
                    <Input
                      id={`model-lab-target-${idx}-channel-id`}
                      type='number'
                      min={1}
                      step={1}
                      value={target.channel_id || ''}
                      onChange={(e) =>
                        props.editor.updateDraft((prev) => {
                          const next = [...prev.inspection_targets]
                          next[idx] = {
                            ...next[idx],
                            channel_id: Number(e.target.value) || 0,
                          }
                          return { ...prev, inspection_targets: next }
                        })
                      }
                    />
                  ) : (
                    <Input
                      id={`model-lab-target-${idx}-group`}
                      value={target.group}
                      placeholder='default'
                      onChange={(e) =>
                        props.editor.updateDraft((prev) => {
                          const next = [...prev.inspection_targets]
                          next[idx] = {
                            ...next[idx],
                            group: e.target.value,
                          }
                          return { ...prev, inspection_targets: next }
                        })
                      }
                    />
                  )}
                </div>
                <div className='space-y-1'>
                  <Label
                    className='text-xs'
                    htmlFor={`model-lab-target-${idx}-endpoint-type`}
                  >
                    {t('Endpoint Type')}
                  </Label>
                  <Select
                    value={target.endpoint_type || 'openai'}
                    onValueChange={(value) =>
                      props.editor.updateDraft((prev) => {
                        const next = [...prev.inspection_targets]
                        next[idx] = {
                          ...next[idx],
                          endpoint_type: value || 'openai',
                        }
                        return { ...prev, inspection_targets: next }
                      })
                    }
                  >
                    <SelectTrigger
                      id={`model-lab-target-${idx}-endpoint-type`}
                      className='w-full'
                    >
                      <SelectValue>
                        {t(
                          ENDPOINT_TYPE_OPTIONS.find(
                            (opt) =>
                              opt.value === (target.endpoint_type || 'openai')
                          )?.label ?? 'OpenAI Chat Completions'
                        )}
                      </SelectValue>
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {ENDPOINT_TYPE_OPTIONS.map((option) => (
                          <SelectItem key={option.value} value={option.value}>
                            {t(option.label)}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </div>
                <div className='space-y-1'>
                  <Label
                    className='text-xs'
                    htmlFor={`model-lab-target-${idx}-reasoning-effort`}
                  >
                    {t('Reasoning Effort')}
                  </Label>
                  <Input
                    id={`model-lab-target-${idx}-reasoning-effort`}
                    value={target.reasoning_effort}
                    placeholder='low, medium, high'
                    onChange={(e) =>
                      props.editor.updateDraft((prev) => {
                        const next = [...prev.inspection_targets]
                        next[idx] = {
                          ...next[idx],
                          reasoning_effort: e.target.value,
                        }
                        return { ...prev, inspection_targets: next }
                      })
                    }
                  />
                </div>
              </div>

              <div className='space-y-1'>
                <Label
                  className='text-xs'
                  htmlFor={`model-lab-target-${idx}-visible-groups`}
                >
                  {t('Target Visible Groups (comma-separated)')}
                </Label>
                <Input
                  id={`model-lab-target-${idx}-visible-groups`}
                  value={
                    props.editor.targetVisibleGroupsText[
                      props.editor.targetRowKeys[idx] ?? target.public_id
                    ] ?? (target.visible_groups ?? []).join(', ')
                  }
                  placeholder='default, vip'
                  aria-describedby={`model-lab-target-${idx}-visible-groups-hint`}
                  onChange={(e) => {
                    const rowKey =
                      props.editor.targetRowKeys[idx] ?? target.public_id
                    props.editor.setTargetVisibleGroupsText((prev) => ({
                      ...prev,
                      [rowKey]: e.target.value,
                    }))
                    props.editor.updateDraft((prev) => {
                      const next = [...prev.inspection_targets]
                      next[idx] = {
                        ...next[idx],
                        visible_groups: splitCSV(e.target.value),
                      }
                      return { ...prev, inspection_targets: next }
                    })
                  }}
                />
                <p
                  id={`model-lab-target-${idx}-visible-groups-hint`}
                  className='text-muted-foreground text-xs'
                >
                  {t(
                    'Leave empty to show this target to everyone who can view the board.'
                  )}
                </p>
              </div>

              <div className='flex flex-wrap items-center justify-between gap-3'>
                <div className='flex flex-wrap items-center gap-4 text-xs'>
                  <label className='flex items-center gap-1.5'>
                    <Checkbox
                      checked={target.suites.includes('degradation')}
                      onCheckedChange={(checked) =>
                        props.editor.updateDraft((prev) => {
                          const next = [...prev.inspection_targets]
                          const set = new Set(next[idx].suites)
                          if (checked) set.add('degradation')
                          else set.delete('degradation')
                          next[idx] = { ...next[idx], suites: [...set] }
                          return { ...prev, inspection_targets: next }
                        })
                      }
                    />
                    {t('Degradation Test')}
                  </label>
                  <label className='flex items-center gap-1.5'>
                    <Checkbox
                      checked={target.suites.includes('fingerprint')}
                      onCheckedChange={(checked) =>
                        props.editor.updateDraft((prev) => {
                          const next = [...prev.inspection_targets]
                          const set = new Set(next[idx].suites)
                          if (checked) set.add('fingerprint')
                          else set.delete('fingerprint')
                          next[idx] = { ...next[idx], suites: [...set] }
                          return { ...prev, inspection_targets: next }
                        })
                      }
                    />
                    {t('Fingerprint Detection')}
                  </label>
                  <div className='flex items-center gap-1.5'>
                    <Switch
                      id={`model-lab-target-${idx}-enabled`}
                      checked={target.enabled}
                      onCheckedChange={(checked) =>
                        props.editor.updateDraft((prev) => {
                          const next = [...prev.inspection_targets]
                          next[idx] = { ...next[idx], enabled: checked }
                          return { ...prev, inspection_targets: next }
                        })
                      }
                    />
                    <Label htmlFor={`model-lab-target-${idx}-enabled`}>
                      {t('Enabled')}
                    </Label>
                  </div>
                </div>
                <Button
                  type='button'
                  size='sm'
                  variant='ghost'
                  aria-label={t('Delete')}
                  onClick={() => {
                    props.editor.updateDraft((prev) => ({
                      ...prev,
                      inspection_targets: prev.inspection_targets.filter(
                        (_, i) => i !== idx
                      ),
                    }))
                    props.editor.setTargetRowKeys((prev) =>
                      prev.filter((_, i) => i !== idx)
                    )
                    const rowKey =
                      props.editor.targetRowKeys[idx] ?? target.public_id
                    props.editor.setTargetVisibleGroupsText((prev) => {
                      const next = { ...prev }
                      delete next[rowKey]
                      return next
                    })
                  }}
                >
                  <Trash2 className='text-destructive size-4' />
                </Button>
              </div>
            </div>
          ))
        )}

        <div className='flex justify-end pt-2'>
          <Button
            type='button'
            disabled={
              !props.editor.isDirty ||
              props.editor.saveSettingsMutation.isPending
            }
            onClick={props.editor.handleSaveSettings}
          >
            {props.editor.saveSettingsMutation.isPending ? (
              <Loader2 className='mr-1.5 size-4 animate-spin' />
            ) : (
              <Save className='mr-1.5 size-4' />
            )}
            {t('Save Model Lab settings')}
          </Button>
        </div>
      </CardContent>
    </Card>
  )
}
