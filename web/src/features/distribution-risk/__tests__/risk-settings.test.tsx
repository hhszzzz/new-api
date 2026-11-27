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
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'

import { DistributionRiskSettings } from '../components/distribution-risk-settings'
import type { DistributionRiskConfig } from '../types'

const config: DistributionRiskConfig = {
  enabled: false,
  mode: 'disabled',
  started_at: 0,
  shadow_days: 7,
  ip_floor: 3,
  user_agent_floor: 3,
  session_floor: 5,
  requests_per_minute_floor: 60,
  concurrency_floor: 20,
  min_requests: 100,
  min_active_days: 3,
}

afterEach(() => cleanup())

test('risk thresholds must be whole numbers inside the accepted range before saving', () => {
  const onSave = vi.fn()
  render(
    <DistributionRiskSettings
      config={config}
      isSaving={false}
      onSave={onSave}
    />
  )

  const input = screen.getByRole('spinbutton', { name: 'IP diversity floor' })
  const enabled = screen.getByRole('switch', {
    name: 'Enable distribution risk detection',
  })
  const saveButton = screen.getByRole('button', { name: 'Save settings' })

  expect(enabled).not.toBeChecked()
  fireEvent.change(input, { target: { value: '1' } })
  expect(input).toHaveAttribute('aria-invalid', 'true')
  expect(screen.getByRole('alert')).toHaveTextContent(
    'Enter a whole number between 2 and 1000.'
  )
  expect(
    screen.getByText('Enter a whole number between 2 and 1000.')
  ).toBeVisible()
  expect(saveButton).toBeDisabled()
  expect(onSave).not.toHaveBeenCalled()

  fireEvent.change(input, { target: { value: '2.5' } })
  expect(input).toHaveAttribute('aria-invalid', 'true')
  expect(saveButton).toBeDisabled()

  fireEvent.change(input, { target: { value: '2' } })
  expect(input).toHaveAttribute('aria-invalid', 'false')
  expect(saveButton).toBeEnabled()
  fireEvent.click(saveButton)
  expect(onSave).toHaveBeenCalledWith({
    enabled: false,
    ip_floor: 2,
    user_agent_floor: 3,
    session_floor: 5,
    requests_per_minute_floor: 60,
    concurrency_floor: 20,
    min_requests: 100,
    min_active_days: 3,
  })
})
