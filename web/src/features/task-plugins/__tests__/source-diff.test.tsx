/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.
*/
import { render, screen } from '@testing-library/react'
import { describe, expect, test } from 'vitest'

import { SourceDiff } from '../components/source-diff'

describe('SourceDiff', () => {
  test('shows changes for small source files', () => {
    const { container } = render(<SourceDiff before='before' after='after' />)

    expect(container).toHaveTextContent('- before')
    expect(container).toHaveTextContent('+ after')
  })

  test.each([
    ['too many lines', '\n'.repeat(2_000), 'x'],
    ['too much text', 'x'.repeat(512 * 1024 + 1), 'y'],
    [
      'too many comparisons',
      `${'x\n'.repeat(1_100)}x`,
      `${'y\n'.repeat(1_100)}y`,
    ],
  ])('does not build a quadratic table for %s', (_reason, before, after) => {
    render(<SourceDiff before={before} after={after} />)

    expect(screen.getByRole('status')).toHaveTextContent(
      'Source is too large to compare.'
    )
  })
})
