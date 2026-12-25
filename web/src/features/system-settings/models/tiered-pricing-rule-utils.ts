import type {
  RequestCondition,
  RequestRuleGroup,
} from '@/features/pricing/lib/billing-expr'

type EditorRequestCondition = RequestCondition & { __uiKey: string }
export type EditorRequestRuleGroup = Omit<RequestRuleGroup, 'conditions'> & {
  __uiKey: string
  conditions: EditorRequestCondition[]
}

let nextEditorItemKey = 0

function createEditorItemKey(prefix: string): string {
  nextEditorItemKey += 1
  return `${prefix}-${nextEditorItemKey}`
}

function readEditorItemKey(value: unknown): string | undefined {
  if (!value || typeof value !== 'object') return undefined
  const key = (value as { __uiKey?: unknown }).__uiKey
  return typeof key === 'string' && key ? key : undefined
}

export function normalizeEditorRequestCondition(
  condition: RequestCondition,
  existingKey?: string
): EditorRequestCondition {
  return {
    ...condition,
    __uiKey:
      existingKey ??
      readEditorItemKey(condition) ??
      createEditorItemKey('request-condition'),
  }
}

export function normalizeEditorRequestRuleGroup(
  group: RequestRuleGroup
): EditorRequestRuleGroup {
  return {
    ...group,
    __uiKey: readEditorItemKey(group) ?? createEditorItemKey('request-group'),
    conditions: (group.conditions || []).map((condition) =>
      normalizeEditorRequestCondition(condition)
    ),
  }
}

export function normalizeEditorRequestRuleGroups(
  groups: RequestRuleGroup[] | null | undefined
): EditorRequestRuleGroup[] {
  return (groups || []).map(normalizeEditorRequestRuleGroup)
}
