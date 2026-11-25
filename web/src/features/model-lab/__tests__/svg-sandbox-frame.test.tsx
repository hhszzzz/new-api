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
import { render, screen } from '@testing-library/react'
import { describe, expect, test, vi } from 'vitest'

import { SvgSandboxFrame } from '../components/svg-sandbox-frame'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string) => key,
  }),
}))

describe('SvgSandboxFrame', () => {
  test('renders SVG inside an isolated sandbox="" iframe with strict CSP', () => {
    const svg =
      '  <svg viewBox="0 0 100 100"><circle cx="50" cy="50" r="20"/></svg>  '
    const { container } = render(
      <SvgSandboxFrame svg={svg} title='Pelican Preview' />
    )

    const iframe = container.querySelector('iframe')
    expect(iframe).not.toBeNull()
    expect(iframe?.getAttribute('sandbox')).toBe('')
    expect(iframe?.getAttribute('referrerpolicy')).toBe('no-referrer')
    expect(iframe?.getAttribute('title')).toBe('Pelican Preview')

    const srcdoc = iframe?.getAttribute('srcdoc') ?? ''
    expect(srcdoc.startsWith('<!DOCTYPE html>')).toBe(true)
    expect(srcdoc).toContain("default-src 'none'")
    expect(srcdoc).toContain("style-src 'unsafe-inline'")
    expect(srcdoc).toContain(
      '<body><svg viewBox="0 0 100 100"><circle cx="50" cy="50" r="20"/></svg></body>'
    )
  })

  test('shows fallback message when SVG is empty', () => {
    const { container } = render(<SvgSandboxFrame svg='   ' />)
    expect(container.querySelector('iframe')).toBeNull()
    expect(screen.getByText('No SVG output available')).toBeTruthy()
  })
})
