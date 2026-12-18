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
import { describe, expect, it, vi } from 'vitest'

const { createInstance } = await import('i18next')
const { I18nextProvider, initReactI18next } = await import('react-i18next')
const { GroupSpecialUsableRulesEditor } =
  await import('../group-special-usable-editor')

const i18n = createInstance()
await i18n.use(initReactI18next).init({
  lng: 'en',
  resources: { en: { translation: {} } },
})

describe('primary-group access rules', () => {
  it('does not offer a target already used by another rule in the same group', async () => {
    const user = userEvent.setup()
    render(
      <I18nextProvider i18n={i18n}>
        <GroupSpecialUsableRulesEditor
          value={JSON.stringify(
            {
              default: { '+:vip': 'Priority access', '+:team': 'Team access' },
            },
            null,
            2
          )}
          groupOptions={['default', 'vip', 'team']}
          onChange={vi.fn()}
        />
      </I18nextProvider>
    )

    const targetSelectors = screen.getAllByRole('combobox', {
      name: 'Group name',
    })
    expect(targetSelectors).toHaveLength(2)
    await user.click(targetSelectors[0])

    expect(
      screen.queryByRole('option', { name: 'team' })
    ).not.toBeInTheDocument()
    expect(screen.getByRole('option', { name: 'vip' })).toBeVisible()
  })
})
