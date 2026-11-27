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
import userEvent from '@testing-library/user-event'
import { describe, expect, test, vi } from 'vitest'

import { ClientPolicyIndicator } from '../client-policy-indicator'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))

vi.mock('@/lib/lobe-icon', () => ({
  getLobeIcon: (name: string) => <span data-client-icon={name} />,
}))

describe('client policy indicator', () => {
  test('keeps brand icons intact and outlines allowed clients in green', async () => {
    const user = userEvent.setup()
    render(
      <ClientPolicyIndicator
        policy={{ mode: 'allow', clients: ['codex', 'claude_code'] }}
      />
    )

    const indicator = screen.getByTestId('client-policy-indicator')
    expect(indicator).toHaveAttribute('data-policy-mode', 'allow')
    expect(indicator.querySelector('[data-slot="avatar"]')).toHaveClass(
      'after:!border-success'
    )
    expect(
      indicator.querySelector('[data-client-icon="Codex.Color"]')
    ).not.toBeNull()

    await user.hover(indicator)
    expect(
      await screen.findByText('Allow only selected clients: Codex, Claude Code')
    ).toBeVisible()
  })

  test('groups Codex surfaces and keeps identifiable client logos in the policy marker', async () => {
    const user = userEvent.setup()
    render(
      <ClientPolicyIndicator
        policy={{
          mode: 'allow',
          clients: [
            'codex_vscode',
            'kimi_code',
            'cline',
            'zcode',
            'antigravity',
          ],
        }}
      />
    )

    const indicator = screen.getByTestId('client-policy-indicator')
    expect(
      indicator.querySelector('[data-client-icon="Codex.Color"]')
    ).not.toBeNull()
    const kimiIcon = indicator.querySelector(
      '[data-testid="client-icon-kimi-code"]'
    )
    expect(kimiIcon).toHaveAttribute('alt', '')
    expect(kimiIcon?.closest('[data-slot="avatar"]')).toHaveClass(
      'after:!border-success'
    )
    expect(indicator.querySelector('[data-client-icon="Cline"]')).not.toBeNull()

    await user.hover(indicator)
    expect(
      await screen.findByText(
        'Allow only selected clients: Codex, Kimi Code, Cline, ZCode, Antigravity'
      )
    ).toBeVisible()
  })

  test('outlines denied clients in red and shows custom client names', async () => {
    const user = userEvent.setup()
    render(
      <ClientPolicyIndicator
        policy={{ mode: 'deny', clients: ['custom_agent'] }}
      />
    )

    const indicator = screen.getByTestId('client-policy-indicator')
    expect(indicator).toHaveAttribute('data-policy-mode', 'deny')
    expect(indicator.querySelector('[data-slot="avatar"]')).toHaveClass(
      'after:!border-destructive'
    )
    expect(indicator.querySelector('svg')).not.toBeNull()

    await user.hover(indicator)
    expect(
      await screen.findByText('Block selected clients: custom_agent')
    ).toBeVisible()
  })

  test('marks an empty allow list as denying every client', async () => {
    const user = userEvent.setup()
    render(<ClientPolicyIndicator policy={{ mode: 'allow', clients: [] }} />)

    const indicator = screen.getByTestId('client-policy-indicator')
    expect(indicator).toHaveAttribute('data-policy-mode', 'allow')
    expect(indicator.querySelector('svg')).not.toBeNull()
    await user.hover(indicator)
    expect(
      await screen.findByText('Allow only selected clients: None')
    ).toBeVisible()
  })

  test.each([
    undefined,
    { mode: 'unrestricted', clients: [] },
    { mode: 'deny', clients: [] },
  ])('does not mark unrestricted policies: %s', (policy) => {
    const result = render(<ClientPolicyIndicator policy={policy} />)
    expect(result.queryByTestId('client-policy-indicator')).toBeNull()
  })
})
