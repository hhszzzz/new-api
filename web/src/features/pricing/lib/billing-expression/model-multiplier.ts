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
import { compileBillingExpression } from './parser'
import type { ExpressionNode } from './types'

export type ModelMultiplierExpression = {
  ast: ExpressionNode
  base: ExpressionNode
  multiplier: number
}

export function modelMultiplierParts(
  root: ExpressionNode
): ModelMultiplierExpression {
  if (root.kind === 'binary' && root.operator === '*') {
    if (
      root.right.kind === 'literal' &&
      typeof root.right.value === 'number' &&
      Number.isFinite(root.right.value) &&
      root.right.value >= 0
    ) {
      return { ast: root, base: root.left, multiplier: root.right.value }
    }
    if (
      root.left.kind === 'literal' &&
      typeof root.left.value === 'number' &&
      Number.isFinite(root.left.value) &&
      root.left.value >= 0
    ) {
      return { ast: root, base: root.right, multiplier: root.left.value }
    }
  }

  return { ast: root, base: root, multiplier: 1 }
}

function parseModelMultiplierExpression(
  source: string
): ModelMultiplierExpression | null {
  const compiled = compileBillingExpression(source)
  return compiled.status === 'ready' ? modelMultiplierParts(compiled.ast) : null
}

export function getModelMultiplier(source: string): number | null {
  return parseModelMultiplierExpression(source)?.multiplier ?? null
}

export function withoutModelMultiplier(source: string): string | null {
  const parsed = parseModelMultiplierExpression(source)
  if (!parsed) return null
  return (
    source.slice(0, parsed.ast.start) +
    source.slice(parsed.base.start, parsed.base.end) +
    source.slice(parsed.ast.end)
  )
}

export function withModelMultiplier(
  source: string,
  multiplier: number
): string | null {
  if (!Number.isFinite(multiplier) || multiplier < 0) return null
  const parsed = parseModelMultiplierExpression(source)
  if (!parsed) return null

  const base = source.slice(parsed.base.start, parsed.base.end)
  const expression =
    multiplier === 1 ? base : `(${base}) * ${String(multiplier)}`
  const next =
    source.slice(0, parsed.ast.start) +
    expression +
    source.slice(parsed.ast.end)
  return compileBillingExpression(next).status === 'ready' ? next : null
}
