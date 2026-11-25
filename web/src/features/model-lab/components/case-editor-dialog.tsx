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
import { useMutation } from '@tanstack/react-query'
import { Loader2, Play } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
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
import { handleServerError } from '@/lib/handle-server-error'

import { previewGradeModelLabCase } from '../api'
import type {
  AdminCasePayload,
  EvalOutcomePreview,
  ModelLabCase,
} from '../types'
import { ResultStatusBadge } from './result-status-badge'
import { SvgSandboxFrame } from './svg-sandbox-frame'

export type CaseEditorDialogProps = {
  open: boolean
  editingCase: ModelLabCase | null
  saving: boolean
  onOpenChange: (open: boolean) => void
  onSave: (payload: AdminCasePayload, editingId?: number) => void
}

function defaultPayload(editing: ModelLabCase | null): AdminCasePayload {
  if (editing) {
    return {
      case_key: editing.case_key,
      category: editing.category || 'reasoning',
      title: editing.title,
      description: editing.description || '',
      system_prompt: editing.system_prompt || '',
      prompt: editing.prompt,
      renderer: editing.renderer || 'markdown',
      evaluator_type: editing.evaluator_type || 'rule_match',
      evaluator_config: editing.evaluator_config || '{}',
      max_tokens: editing.max_tokens || 2048,
      temperature: editing.temperature ?? null,
      weight: editing.weight || 1,
      enabled: editing.enabled,
      include_in_board: editing.include_in_board,
      allow_self_test: editing.allow_self_test,
      sort_order: editing.sort_order || 100,
    }
  }
  return {
    case_key: '',
    category: 'reasoning',
    title: '',
    description: '',
    system_prompt: '',
    prompt: '',
    renderer: 'markdown',
    evaluator_type: 'rule_match',
    evaluator_config: JSON.stringify(
      {
        mode: 'numeric',
        expected: '42',
        case_sensitive: false,
      },
      null,
      2
    ),
    max_tokens: 2048,
    temperature: null,
    weight: 1,
    enabled: true,
    include_in_board: true,
    allow_self_test: true,
    sort_order: 100,
  }
}

export function CaseEditorDialog(props: CaseEditorDialogProps) {
  const { t } = useTranslation()
  const [form, setForm] = useState<AdminCasePayload>(() =>
    defaultPayload(props.editingCase)
  )
  const [sampleText, setSampleText] = useState('')
  const [previewResult, setPreviewResult] = useState<EvalOutcomePreview | null>(
    null
  )

  const previewMutation = useMutation({
    mutationFn: () => previewGradeModelLabCase(form, sampleText),
    onSuccess: (data) => {
      setPreviewResult(data)
    },
    onError: (err) => {
      handleServerError(err, t('Preview grading failed'))
    },
  })

  const isBuiltin = props.editingCase?.source === 'builtin'

  const handleSubmit = () => {
    if (!form.title.trim()) {
      toast.error(t('Title is required'))
      return
    }
    if (!form.prompt.trim()) {
      toast.error(t('Prompt is required'))
      return
    }
    if (form.evaluator_config.trim()) {
      try {
        JSON.parse(form.evaluator_config)
      } catch {
        toast.error(t('Evaluator config must be valid JSON'))
        return
      }
    }
    props.onSave(form, props.editingCase?.id)
  }

  return (
    <Dialog open={props.open} onOpenChange={props.onOpenChange}>
      <DialogContent className='max-h-[90vh] overflow-y-auto sm:max-w-3xl'>
        <DialogHeader>
          <DialogTitle>
            {props.editingCase
              ? t('Edit Degradation Case')
              : t('Create Degradation Case')}
          </DialogTitle>
          <DialogDescription>
            {t(
              'Configure the prompt, renderer, and automated evaluator rules for this benchmark case.'
            )}
          </DialogDescription>
        </DialogHeader>

        <div className='space-y-4'>
          <div className='grid gap-3 sm:grid-cols-2'>
            <div className='space-y-1.5'>
              <Label>{t('Title')}</Label>
              <Input
                value={form.title}
                maxLength={128}
                onChange={(e) => setForm({ ...form, title: e.target.value })}
                placeholder={t('e.g. Pelican on a Bicycle')}
              />
            </div>
            <div className='space-y-1.5'>
              <Label>{t('Case Key')}</Label>
              <Input
                value={form.case_key}
                disabled={isBuiltin}
                maxLength={64}
                onChange={(e) => setForm({ ...form, case_key: e.target.value })}
                placeholder={t('Auto-generated if empty')}
              />
            </div>
          </div>

          <div className='grid gap-3 sm:grid-cols-3'>
            <div className='space-y-1.5'>
              <Label>{t('Category')}</Label>
              <Select
                value={form.category}
                onValueChange={(val) =>
                  setForm({ ...form, category: val || 'reasoning' })
                }
              >
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value='svg'>svg</SelectItem>
                  <SelectItem value='reasoning'>reasoning</SelectItem>
                  <SelectItem value='logic'>logic</SelectItem>
                  <SelectItem value='coding'>coding</SelectItem>
                  <SelectItem value='custom'>custom</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className='space-y-1.5'>
              <Label>{t('Renderer')}</Label>
              <Select
                value={form.renderer}
                onValueChange={(val) =>
                  setForm({ ...form, renderer: val || 'markdown' })
                }
              >
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value='markdown'>markdown</SelectItem>
                  <SelectItem value='svg_sandbox'>svg_sandbox</SelectItem>
                  <SelectItem value='code'>code</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className='space-y-1.5'>
              <Label>{t('Evaluator Type')}</Label>
              <Select
                value={form.evaluator_type}
                onValueChange={(val) =>
                  setForm({ ...form, evaluator_type: val || 'rule_match' })
                }
              >
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value='rule_match'>rule_match</SelectItem>
                  <SelectItem value='svg_structure'>svg_structure</SelectItem>
                  <SelectItem value='llm_judge'>llm_judge</SelectItem>
                </SelectContent>
              </Select>
            </div>
          </div>

          <div className='space-y-1.5'>
            <Label>{t('Description')}</Label>
            <Input
              value={form.description}
              onChange={(e) =>
                setForm({ ...form, description: e.target.value })
              }
            />
          </div>

          <div className='space-y-1.5'>
            <Label>{t('System Prompt (optional)')}</Label>
            <Textarea
              rows={2}
              value={form.system_prompt}
              onChange={(e) =>
                setForm({ ...form, system_prompt: e.target.value })
              }
            />
          </div>

          <div className='space-y-1.5'>
            <Label>{t('User Prompt')}</Label>
            <Textarea
              rows={4}
              value={form.prompt}
              onChange={(e) => setForm({ ...form, prompt: e.target.value })}
            />
          </div>

          <div className='space-y-1.5'>
            <Label>{t('Evaluator Config (JSON)')}</Label>
            <Textarea
              rows={5}
              className='font-mono text-xs'
              value={form.evaluator_config}
              onChange={(e) =>
                setForm({ ...form, evaluator_config: e.target.value })
              }
            />
          </div>

          <div className='grid gap-3 sm:grid-cols-4'>
            <div className='space-y-1.5'>
              <Label>{t('Max Tokens')}</Label>
              <Input
                type='number'
                min={64}
                max={8192}
                value={form.max_tokens}
                onChange={(e) =>
                  setForm({
                    ...form,
                    max_tokens: Number(e.target.value) || 2048,
                  })
                }
              />
            </div>
            <div className='space-y-1.5'>
              <Label>{t('Weight')}</Label>
              <Input
                type='number'
                step='0.1'
                min={0.1}
                value={form.weight}
                onChange={(e) =>
                  setForm({ ...form, weight: Number(e.target.value) || 1 })
                }
              />
            </div>
            <div className='space-y-1.5'>
              <Label>{t('Sort Order')}</Label>
              <Input
                type='number'
                value={form.sort_order}
                onChange={(e) =>
                  setForm({ ...form, sort_order: Number(e.target.value) || 0 })
                }
              />
            </div>
            <div className='space-y-1.5'>
              <Label>{t('Temperature (optional)')}</Label>
              <Input
                type='number'
                step='0.1'
                min={0}
                max={2}
                value={form.temperature ?? ''}
                placeholder={t('Default')}
                onChange={(e) =>
                  setForm({
                    ...form,
                    temperature:
                      e.target.value === '' ? null : Number(e.target.value),
                  })
                }
              />
            </div>
          </div>

          <div className='grid gap-3 sm:grid-cols-3'>
            <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
              <Label>{t('Enabled')}</Label>
              <Switch
                checked={form.enabled}
                onCheckedChange={(checked) =>
                  setForm({ ...form, enabled: checked })
                }
              />
            </div>
            <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
              <Label>{t('Include in Board')}</Label>
              <Switch
                checked={form.include_in_board}
                onCheckedChange={(checked) =>
                  setForm({ ...form, include_in_board: checked })
                }
              />
            </div>
            <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
              <Label>{t('Allow Self-Test')}</Label>
              <Switch
                checked={form.allow_self_test}
                onCheckedChange={(checked) =>
                  setForm({ ...form, allow_self_test: checked })
                }
              />
            </div>
          </div>

          <div className='space-y-2 rounded-lg border p-3'>
            <div className='flex items-center justify-between'>
              <span className='text-sm font-medium'>
                {t('Preview Grader (Dry Run)')}
              </span>
              <Button
                type='button'
                size='sm'
                variant='outline'
                disabled={previewMutation.isPending || !sampleText.trim()}
                onClick={() => previewMutation.mutate()}
              >
                {previewMutation.isPending ? (
                  <Loader2 className='mr-1.5 size-3.5 animate-spin' />
                ) : (
                  <Play className='mr-1.5 size-3.5' />
                )}
                {t('Run Preview')}
              </Button>
            </div>
            <Textarea
              rows={3}
              value={sampleText}
              onChange={(e) => setSampleText(e.target.value)}
              placeholder={t(
                'Paste a sample model response (or SVG markup) to verify how this case evaluates it.'
              )}
            />
            {previewResult ? (
              <div className='bg-muted/40 space-y-2 rounded-md border p-2.5 text-xs'>
                <div className='flex items-center gap-2'>
                  <ResultStatusBadge status={previewResult.status} />
                  {previewResult.score != null ? (
                    <span className='font-semibold'>
                      {t('Score')}: {previewResult.score}
                    </span>
                  ) : null}
                  <span className='text-muted-foreground'>
                    {previewResult.summary}
                  </span>
                </div>
                {previewResult.artifact_type === 'svg' &&
                previewResult.artifact_content ? (
                  <SvgSandboxFrame
                    svg={previewResult.artifact_content}
                    heightClassName='h-40'
                  />
                ) : null}
              </div>
            ) : null}
          </div>
        </div>

        <DialogFooter>
          <Button
            type='button'
            variant='outline'
            onClick={() => props.onOpenChange(false)}
          >
            {t('Cancel')}
          </Button>
          <Button type='button' disabled={props.saving} onClick={handleSubmit}>
            {props.saving ? (
              <Loader2 className='mr-1.5 size-4 animate-spin' />
            ) : null}
            {t('Save Case')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
