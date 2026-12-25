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

import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import type { ModelLabVisibility } from '@/features/model-lab/types'

import {
  VISIBILITY_OPTIONS,
  VISIBILITY_LABELS,
} from './model-lab-settings-utils'
import type { ModelLabSettingsEditor } from './use-model-lab-settings'

export function ModelLabAccessSettings(props: {
  editor: Pick<
    ModelLabSettingsEditor,
    | 'draft'
    | 'updateDraft'
    | 'boardGroupsText'
    | 'setBoardGroupsText'
    | 'markDirty'
    | 'selfTestGroupsText'
    | 'setSelfTestGroupsText'
  >
}) {
  const { t } = useTranslation()
  return (
    <Card>
      <CardHeader>
        <CardTitle className='text-base'>
          {t('Modules & Access Policy')}
        </CardTitle>
        <CardDescription>
          {t(
            'Control sidebar visibility and permissions for Degradation Test and Fingerprint Detection.'
          )}
        </CardDescription>
      </CardHeader>
      <CardContent className='space-y-4'>
        <div className='grid gap-4 md:grid-cols-2'>
          <div className='flex items-center justify-between rounded-lg border p-3'>
            <div>
              <Label htmlFor='model-lab-degradation-enabled'>
                {t('Enable Degradation Test')}
              </Label>
              <p className='text-muted-foreground text-xs'>
                {t('Expose Degradation Test under Resources in sidebar')}
              </p>
            </div>
            <Switch
              id='model-lab-degradation-enabled'
              checked={props.editor.draft.degradation_enabled}
              onCheckedChange={(checked) =>
                props.editor.updateDraft((prev) => ({
                  ...prev,
                  degradation_enabled: checked,
                }))
              }
            />
          </div>
          <div className='flex items-center justify-between rounded-lg border p-3'>
            <div>
              <Label htmlFor='model-lab-fingerprint-enabled'>
                {t('Enable Fingerprint Detection')}
              </Label>
              <p className='text-muted-foreground text-xs'>
                {t('Expose Fingerprint Detection under Resources in sidebar')}
              </p>
            </div>
            <Switch
              id='model-lab-fingerprint-enabled'
              checked={props.editor.draft.fingerprint_enabled}
              onCheckedChange={(checked) =>
                props.editor.updateDraft((prev) => ({
                  ...prev,
                  fingerprint_enabled: checked,
                }))
              }
            />
          </div>
        </div>

        <div className='grid gap-4 md:grid-cols-2'>
          <div className='space-y-1.5'>
            <Label htmlFor='model-lab-board-visibility'>
              {t('Inspection Board Visibility')}
            </Label>
            <Select
              value={props.editor.draft.board_visibility}
              onValueChange={(val) =>
                props.editor.updateDraft((prev) => ({
                  ...prev,
                  board_visibility:
                    (val as ModelLabVisibility) || 'all_authenticated',
                }))
              }
            >
              <SelectTrigger id='model-lab-board-visibility' className='w-full'>
                <SelectValue>
                  {t(VISIBILITY_LABELS[props.editor.draft.board_visibility])}
                </SelectValue>
              </SelectTrigger>
              <SelectContent>
                {VISIBILITY_OPTIONS.map((opt) => (
                  <SelectItem key={opt} value={opt}>
                    {t(VISIBILITY_LABELS[opt])}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className='space-y-1.5'>
            <Label htmlFor='model-lab-board-groups'>
              {t('Board Allowed Groups (comma-separated)')}
            </Label>
            <Input
              id='model-lab-board-groups'
              value={props.editor.boardGroupsText}
              disabled={
                props.editor.draft.board_visibility !== 'allowed_groups'
              }
              onChange={(e) => {
                props.editor.setBoardGroupsText(e.target.value)
                props.editor.markDirty()
              }}
              placeholder='default, vip'
            />
          </div>

          <div className='space-y-1.5'>
            <Label htmlFor='model-lab-self-test-visibility'>
              {t('Online Self-Test Visibility')}
            </Label>
            <Select
              value={props.editor.draft.self_test_visibility}
              onValueChange={(val) =>
                props.editor.updateDraft((prev) => ({
                  ...prev,
                  self_test_visibility:
                    (val as ModelLabVisibility) || 'all_authenticated',
                }))
              }
            >
              <SelectTrigger
                id='model-lab-self-test-visibility'
                className='w-full'
              >
                <SelectValue>
                  {t(
                    VISIBILITY_LABELS[props.editor.draft.self_test_visibility]
                  )}
                </SelectValue>
              </SelectTrigger>
              <SelectContent>
                {VISIBILITY_OPTIONS.map((opt) => (
                  <SelectItem key={opt} value={opt}>
                    {t(VISIBILITY_LABELS[opt])}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className='space-y-1.5'>
            <Label htmlFor='model-lab-self-test-groups'>
              {t('Self-Test Allowed Groups (comma-separated)')}
            </Label>
            <Input
              id='model-lab-self-test-groups'
              value={props.editor.selfTestGroupsText}
              disabled={
                props.editor.draft.self_test_visibility !== 'allowed_groups'
              }
              onChange={(e) => {
                props.editor.setSelfTestGroupsText(e.target.value)
                props.editor.markDirty()
              }}
              placeholder='default, vip'
            />
          </div>
        </div>
      </CardContent>
    </Card>
  )
}
