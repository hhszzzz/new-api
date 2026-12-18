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
import { useRef, useState } from 'react'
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
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import { previewGradeModelLabCase } from '../api'
import {
  modelLabCategoryLabel,
  modelLabEvaluatorLabel,
  modelLabRendererLabel,
} from '../lib/display'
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

type CaseEditorDraft = Omit<
  AdminCasePayload,
  'max_tokens' | 'temperature' | 'weight' | 'sort_order'
> & {
  max_tokens: string
  temperature: string
  weight: string
  sort_order: string
}

function defaultPayload(editing: ModelLabCase | null): CaseEditorDraft {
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
      max_tokens: String(editing.max_tokens ?? 2048),
      temperature:
        editing.temperature == null ? '' : String(editing.temperature),
      weight: String(editing.weight ?? 1),
      enabled: editing.enabled,
      include_in_board: editing.include_in_board,
      allow_self_test: editing.allow_self_test,
      sort_order: String(editing.sort_order ?? 100),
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
    max_tokens: '2048',
    temperature: '',
    weight: '1',
    enabled: true,
    include_in_board: true,
    allow_self_test: true,
    sort_order: '100',
  }
}

export function CaseEditorDialog(props: CaseEditorDialogProps) {
  const instanceKey = `${props.open ? 'open' : 'closed'}:${props.editingCase?.id ?? 'new'}`
  return <CaseEditorDialogForm key={instanceKey} {...props} />
}

function CaseEditorDialogForm(props: CaseEditorDialogProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [form, setForm] = useState<CaseEditorDraft>(() =>
    defaultPayload(props.editingCase)
  )
  const [sampleText, setSampleText] = useState('')
  const [previewResult, setPreviewResult] = useState<{
    signature: string
    data: EvalOutcomePreview
  } | null>(null)
  const previewRunId = useRef(0)

  const previewMutation = useMutation({
    mutationFn: (request: {
      caseDraft: AdminCasePayload
      sampleText: string
      runId: number
      signature: string
    }) => previewGradeModelLabCase(request.caseDraft, request.sampleText),
    onSuccess: (data, request) => {
      if (request.runId === previewRunId.current) {
        setPreviewResult({ signature: request.signature, data })
      }
    },
    onError: (err, request) => {
      if (request.runId === previewRunId.current) {
        handleServerError(err, t('Preview grading failed'))
      }
    },
  })

  const invalidatePreview = () => {
    previewRunId.current += 1
    setPreviewResult(null)
    previewMutation.reset()
  }
  const updateForm = (changes: Partial<CaseEditorDraft>) => {
    invalidatePreview()
    setForm((current) => ({ ...current, ...changes }))
  }
  const updateSampleText = (value: string) => {
    invalidatePreview()
    setSampleText(value)
  }

  const buildPayload = (): AdminCasePayload | null => {
    const maxTokens = form.max_tokens === '' ? 2048 : Number(form.max_tokens)
    if (
      !Number.isSafeInteger(maxTokens) ||
      maxTokens < 64 ||
      maxTokens > 8192
    ) {
      toast.error(
        t('Please enter a whole number between {{min}} and {{max}}.', {
          min: 64,
          max: 8192,
        })
      )
      return null
    }

    const weight = form.weight === '' ? 1 : Number(form.weight)
    if (!Number.isFinite(weight) || weight <= 0) {
      toast.error(t('Please enter a valid number'))
      return null
    }

    const sortOrder = form.sort_order === '' ? 0 : Number(form.sort_order)
    if (!Number.isSafeInteger(sortOrder)) {
      toast.error(t('Sort order must be a whole number.'))
      return null
    }

    const temperature =
      form.temperature === '' ? null : Number(form.temperature)
    if (
      temperature !== null &&
      (!Number.isFinite(temperature) || temperature < 0 || temperature > 2)
    ) {
      toast.error(t('Please enter a valid number'))
      return null
    }

    return {
      ...form,
      max_tokens: maxTokens,
      temperature,
      weight,
      sort_order: sortOrder,
    }
  }

  const currentPreviewSignature = JSON.stringify([form, sampleText])
  const currentPreviewResult =
    previewResult?.signature === currentPreviewSignature
      ? previewResult.data
      : null

  const runPreview = () => {
    const caseDraft = buildPayload()
    if (!caseDraft) return
    const runId = ++previewRunId.current
    previewMutation.mutate({
      caseDraft,
      sampleText,
      runId,
      signature: JSON.stringify([form, sampleText]),
    })
  }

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
    const payload = buildPayload()
    if (!payload) return
    props.onSave(payload, props.editingCase?.id)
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
              <Label htmlFor='model-lab-case-title'>{t('Title')}</Label>
              <Input
                id='model-lab-case-title'
                value={form.title}
                maxLength={128}
                onChange={(e) => updateForm({ title: e.target.value })}
                placeholder={t('e.g. Pelican on a Bicycle')}
              />
            </div>
            <div className='space-y-1.5'>
              <Label htmlFor='model-lab-case-key'>{t('Case Key')}</Label>
              <Input
                id='model-lab-case-key'
                value={form.case_key}
                disabled={isBuiltin}
                maxLength={64}
                onChange={(e) => updateForm({ case_key: e.target.value })}
                placeholder={t('Auto-generated if empty')}
              />
            </div>
          </div>

          <div className='grid gap-3 sm:grid-cols-3'>
            <div className='space-y-1.5'>
              <Label htmlFor='model-lab-case-category'>{t('Category')}</Label>
              <Select
                value={form.category}
                onValueChange={(val) =>
                  updateForm({ category: val || 'reasoning' })
                }
              >
                <SelectTrigger id='model-lab-case-category' className='w-full'>
                  <SelectValue>
                    {modelLabCategoryLabel(form.category, t)}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value='svg'>
                    {modelLabCategoryLabel('svg', t)}
                  </SelectItem>
                  <SelectItem value='math'>
                    {modelLabCategoryLabel('math', t)}
                  </SelectItem>
                  <SelectItem value='reasoning'>
                    {modelLabCategoryLabel('reasoning', t)}
                  </SelectItem>
                  <SelectItem value='logic'>
                    {modelLabCategoryLabel('logic', t)}
                  </SelectItem>
                  <SelectItem value='coding'>
                    {modelLabCategoryLabel('coding', t)}
                  </SelectItem>
                  <SelectItem value='custom'>
                    {modelLabCategoryLabel('custom', t)}
                  </SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className='space-y-1.5'>
              <Label htmlFor='model-lab-case-renderer'>{t('Renderer')}</Label>
              <Select
                value={form.renderer}
                onValueChange={(val) =>
                  updateForm({ renderer: val || 'markdown' })
                }
              >
                <SelectTrigger id='model-lab-case-renderer' className='w-full'>
                  <SelectValue>
                    {modelLabRendererLabel(form.renderer, t)}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value='markdown'>
                    {modelLabRendererLabel('markdown', t)}
                  </SelectItem>
                  <SelectItem value='svg_sandbox'>
                    {modelLabRendererLabel('svg_sandbox', t)}
                  </SelectItem>
                  <SelectItem value='code'>
                    {modelLabRendererLabel('code', t)}
                  </SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className='space-y-1.5'>
              <Label htmlFor='model-lab-case-evaluator'>
                {t('Evaluator Type')}
              </Label>
              <Select
                value={form.evaluator_type}
                onValueChange={(val) =>
                  updateForm({ evaluator_type: val || 'rule_match' })
                }
              >
                <SelectTrigger id='model-lab-case-evaluator' className='w-full'>
                  <SelectValue>
                    {modelLabEvaluatorLabel(form.evaluator_type, t)}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value='rule_match'>
                    {modelLabEvaluatorLabel('rule_match', t)}
                  </SelectItem>
                  <SelectItem value='svg_structure'>
                    {modelLabEvaluatorLabel('svg_structure', t)}
                  </SelectItem>
                  <SelectItem value='llm_judge'>
                    {modelLabEvaluatorLabel('llm_judge', t)}
                  </SelectItem>
                </SelectContent>
              </Select>
            </div>
          </div>

          <div className='space-y-1.5'>
            <Label htmlFor='model-lab-case-description'>
              {t('Description')}
            </Label>
            <Input
              id='model-lab-case-description'
              value={form.description}
              onChange={(e) => updateForm({ description: e.target.value })}
            />
          </div>

          <div className='space-y-1.5'>
            <Label htmlFor='model-lab-case-system-prompt'>
              {t('System Prompt (optional)')}
            </Label>
            <Textarea
              id='model-lab-case-system-prompt'
              rows={2}
              value={form.system_prompt}
              onChange={(e) => updateForm({ system_prompt: e.target.value })}
            />
          </div>

          <div className='space-y-1.5'>
            <Label htmlFor='model-lab-case-prompt'>{t('User Prompt')}</Label>
            <Textarea
              id='model-lab-case-prompt'
              rows={4}
              value={form.prompt}
              onChange={(e) => updateForm({ prompt: e.target.value })}
            />
          </div>

          <div className='space-y-1.5'>
            <Label htmlFor='model-lab-case-evaluator-config'>
              {t('Evaluator Config (JSON)')}
            </Label>
            <Textarea
              id='model-lab-case-evaluator-config'
              rows={5}
              className='font-mono text-xs'
              value={form.evaluator_config}
              onChange={(e) => updateForm({ evaluator_config: e.target.value })}
            />
          </div>

          <div className='grid gap-3 sm:grid-cols-4'>
            <div className='space-y-1.5'>
              <Label htmlFor='model-lab-case-max-tokens'>
                {t('Max Tokens')}
              </Label>
              <Input
                id='model-lab-case-max-tokens'
                type='number'
                min={64}
                max={8192}
                value={form.max_tokens}
                onChange={(e) => updateForm({ max_tokens: e.target.value })}
              />
            </div>
            <div className='space-y-1.5'>
              <Label htmlFor='model-lab-case-weight'>{t('Weight')}</Label>
              <Input
                id='model-lab-case-weight'
                type='number'
                step='0.1'
                min={0.1}
                value={form.weight}
                onChange={(e) => updateForm({ weight: e.target.value })}
              />
            </div>
            <div className='space-y-1.5'>
              <Label htmlFor='model-lab-case-sort-order'>
                {t('Sort Order')}
              </Label>
              <Input
                id='model-lab-case-sort-order'
                type='number'
                value={form.sort_order}
                onChange={(e) => updateForm({ sort_order: e.target.value })}
              />
            </div>
            <div className='space-y-1.5'>
              <Label htmlFor='model-lab-case-temperature'>
                {t('Temperature (optional)')}
              </Label>
              <Input
                id='model-lab-case-temperature'
                type='number'
                step='0.1'
                min={0}
                max={2}
                value={form.temperature ?? ''}
                placeholder={t('Default')}
                onChange={(e) => updateForm({ temperature: e.target.value })}
              />
            </div>
          </div>

          <div className='grid gap-3 sm:grid-cols-3'>
            <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
              <Label htmlFor='model-lab-case-enabled'>{t('Enabled')}</Label>
              <Switch
                id='model-lab-case-enabled'
                checked={form.enabled}
                onCheckedChange={(checked) => updateForm({ enabled: checked })}
              />
            </div>
            <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
              <Label htmlFor='model-lab-case-include-board'>
                {t('Include in Board')}
              </Label>
              <Switch
                id='model-lab-case-include-board'
                checked={form.include_in_board}
                onCheckedChange={(checked) =>
                  updateForm({ include_in_board: checked })
                }
              />
            </div>
            <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
              <Label htmlFor='model-lab-case-allow-self-test'>
                {t('Allow Self-Test')}
              </Label>
              <Switch
                id='model-lab-case-allow-self-test'
                checked={form.allow_self_test}
                onCheckedChange={(checked) =>
                  updateForm({ allow_self_test: checked })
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
                onClick={runPreview}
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
              onChange={(e) => updateSampleText(e.target.value)}
              id='model-lab-case-preview-sample'
              aria-label={t(
                'Paste a sample model response (or SVG markup) to verify how this case evaluates it.'
              )}
              placeholder={t(
                'Paste a sample model response (or SVG markup) to verify how this case evaluates it.'
              )}
            />
            {currentPreviewResult ? (
              <div className='bg-muted/40 space-y-2 rounded-md border p-2.5 text-xs'>
                <div className='flex items-center gap-2'>
                  <ResultStatusBadge status={currentPreviewResult.status} />
                  {currentPreviewResult.score != null ? (
                    <span className='font-semibold'>
                      {t('Score')}:{' '}
                      {formatNumber(currentPreviewResult.score, locale)}
                    </span>
                  ) : null}
                  <span className='text-muted-foreground'>
                    {currentPreviewResult.summary}
                  </span>
                </div>
                {currentPreviewResult.artifact_type === 'svg' &&
                currentPreviewResult.artifact_content ? (
                  <SvgSandboxFrame
                    svg={currentPreviewResult.artifact_content}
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
