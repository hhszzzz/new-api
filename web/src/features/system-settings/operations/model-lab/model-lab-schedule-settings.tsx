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

import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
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
import { Textarea } from '@/components/ui/textarea'

import {
  readNumberInputValue,
  numberInputValue,
  boundedSettingValue,
} from './model-lab-settings-utils'
import type { ModelLabSettingsEditor } from './use-model-lab-settings'

export function ModelLabScheduleSettings(props: {
  editor: Pick<
    ModelLabSettingsEditor,
    'draft' | 'updateDraft' | 'bankUrlsText' | 'setBankUrlsText' | 'markDirty'
  >
}) {
  const { t } = useTranslation()
  return (
    <Card>
      <CardHeader>
        <CardTitle className='text-base'>
          {t('Rate Limits, Schedule & Probe Defaults')}
        </CardTitle>
      </CardHeader>
      <CardContent className='space-y-4'>
        <div className='grid gap-4 sm:grid-cols-3'>
          <div className='space-y-1.5'>
            <Label htmlFor='model-lab-self-test-cooldown'>
              {t('Self-Test Cooldown (seconds)')}
            </Label>
            <Input
              id='model-lab-self-test-cooldown'
              type='number'
              min={0}
              max={600}
              step={1}
              value={numberInputValue(
                props.editor.draft.self_test_cooldown_seconds
              )}
              onChange={(e) =>
                props.editor.updateDraft((prev) => ({
                  ...prev,
                  self_test_cooldown_seconds: readNumberInputValue(
                    e.target.value
                  ),
                }))
              }
            />
          </div>
          <div className='space-y-1.5'>
            <Label htmlFor='model-lab-self-test-max-concurrent'>
              {t('Max Concurrent Self-Tests / User')}
            </Label>
            <Input
              id='model-lab-self-test-max-concurrent'
              type='number'
              min={1}
              max={5}
              step={1}
              value={numberInputValue(
                props.editor.draft.self_test_max_concurrent_per_user
              )}
              onChange={(e) =>
                props.editor.updateDraft((prev) => ({
                  ...prev,
                  self_test_max_concurrent_per_user: readNumberInputValue(
                    e.target.value
                  ),
                }))
              }
            />
          </div>
          <div className='space-y-1.5'>
            <Label htmlFor='model-lab-self-test-daily-limit'>
              {t('Daily Self-Test Limit / User (0 = unlimited)')}
            </Label>
            <Input
              id='model-lab-self-test-daily-limit'
              type='number'
              min={0}
              max={1000}
              step={1}
              value={numberInputValue(
                props.editor.draft.self_test_daily_limit_per_user
              )}
              onChange={(e) =>
                props.editor.updateDraft((prev) => ({
                  ...prev,
                  self_test_daily_limit_per_user: readNumberInputValue(
                    e.target.value
                  ),
                }))
              }
            />
          </div>
        </div>

        <div className='grid gap-4 sm:grid-cols-3'>
          <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
            <Label htmlFor='model-lab-schedule-enabled'>
              {t('Scheduled Inspection')}
            </Label>
            <Switch
              id='model-lab-schedule-enabled'
              checked={props.editor.draft.schedule_enabled}
              onCheckedChange={(checked) =>
                props.editor.updateDraft((prev) => ({
                  ...prev,
                  schedule_enabled: checked,
                }))
              }
            />
          </div>
          <div className='space-y-1.5'>
            <Label htmlFor='model-lab-schedule-interval'>
              {t('Schedule Interval (minutes)')}
            </Label>
            <Input
              id='model-lab-schedule-interval'
              type='number'
              min={30}
              max={10080}
              step={1}
              value={numberInputValue(
                props.editor.draft.schedule_interval_minutes
              )}
              onChange={(e) =>
                props.editor.updateDraft((prev) => ({
                  ...prev,
                  schedule_interval_minutes: readNumberInputValue(
                    e.target.value
                  ),
                }))
              }
            />
          </div>
          <div className='space-y-1.5'>
            <Label htmlFor='model-lab-retention-days'>
              {t('Result Retention (days)')}
            </Label>
            <Input
              id='model-lab-retention-days'
              type='number'
              min={1}
              max={365}
              step={1}
              value={numberInputValue(props.editor.draft.retention_days)}
              onChange={(e) =>
                props.editor.updateDraft((prev) => ({
                  ...prev,
                  retention_days: readNumberInputValue(e.target.value),
                }))
              }
            />
          </div>
        </div>

        <div className='grid gap-4 sm:grid-cols-3'>
          <div className='space-y-1.5'>
            <Label htmlFor='model-lab-fingerprint-samples'>
              {t('Default Fingerprint Samples (1-3)')}
            </Label>
            <Select
              value={String(props.editor.draft.lmfp_samples)}
              onValueChange={(value) => {
                const samples = boundedSettingValue(Number(value), 1, 3, 3)
                props.editor.updateDraft((prev) => ({
                  ...prev,
                  lmfp_samples: samples,
                  lmfp_strict: samples < 3 ? false : prev.lmfp_strict,
                }))
              }}
            >
              <SelectTrigger
                id='model-lab-fingerprint-samples'
                className='w-full'
              >
                <SelectValue>
                  {t('{{count}} samples', {
                    count: props.editor.draft.lmfp_samples,
                  })}
                </SelectValue>
              </SelectTrigger>
              <SelectContent>
                {[1, 2, 3].map((count) => (
                  <SelectItem key={count} value={String(count)}>
                    {t('{{count}} samples', { count })}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
            <Label htmlFor='model-lab-fingerprint-strict'>
              {t('Fingerprint Strict Mode')}
            </Label>
            <Switch
              id='model-lab-fingerprint-strict'
              checked={props.editor.draft.lmfp_strict}
              disabled={props.editor.draft.lmfp_samples < 3}
              onCheckedChange={(checked) =>
                props.editor.updateDraft((prev) => ({
                  ...prev,
                  lmfp_strict: checked,
                }))
              }
            />
          </div>
          <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
            <Label htmlFor='model-lab-tokenizer-probe'>
              {t('Enable Tokenizer Probe by Default')}
            </Label>
            <Switch
              id='model-lab-tokenizer-probe'
              checked={props.editor.draft.tokenizer_probe_enabled}
              onCheckedChange={(checked) =>
                props.editor.updateDraft((prev) => ({
                  ...prev,
                  tokenizer_probe_enabled: checked,
                }))
              }
            />
          </div>
        </div>

        <div className='grid gap-4 md:grid-cols-2'>
          <div className='space-y-1.5'>
            <Label htmlFor='model-lab-judge-model'>
              {t('LLM Judge Model (optional)')}
            </Label>
            <Input
              id='model-lab-judge-model'
              value={props.editor.draft.judge_model}
              onChange={(e) =>
                props.editor.updateDraft((prev) => ({
                  ...prev,
                  judge_model: e.target.value,
                }))
              }
              placeholder='gpt-4o-mini'
            />
          </div>
          <div className='space-y-1.5'>
            <Label htmlFor='model-lab-judge-group'>
              {t('LLM Judge Group (optional)')}
            </Label>
            <Input
              id='model-lab-judge-group'
              value={props.editor.draft.judge_group}
              onChange={(e) =>
                props.editor.updateDraft((prev) => ({
                  ...prev,
                  judge_group: e.target.value,
                }))
              }
              placeholder='default'
            />
          </div>
        </div>

        <div className='space-y-1.5'>
          <Label htmlFor='model-lab-reference-bank-urls'>
            {t(
              'Custom LMFP Reference Bank URLs (optional, one HTTPS URL per line)'
            )}
          </Label>
          <Textarea
            id='model-lab-reference-bank-urls'
            rows={2}
            value={props.editor.bankUrlsText}
            onChange={(e) => {
              props.editor.setBankUrlsText(e.target.value)
              props.editor.markDirty()
            }}
            placeholder='https://lm.ikale.io/data.bin'
          />
        </div>
      </CardContent>
    </Card>
  )
}
