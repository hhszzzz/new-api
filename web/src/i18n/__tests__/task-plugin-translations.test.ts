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
import { describe, expect, test } from 'vitest'

import { resources } from '../config'

const TASK_PLUGIN_KEYS = [
  'Built-in (Native)',
  'Open full page',
  'Controlled from the Request processing page',
] as const

describe('task plugin translations', () => {
  test.each(Object.entries(resources))(
    '%s keeps task plugin keys inside the translation namespace',
    (_, locale) => {
      for (const key of TASK_PLUGIN_KEYS) {
        expect(locale.translation[key]).toEqual(expect.any(String))
        expect(locale.translation[key].trim()).not.toBe('')
      }
    }
  )
})
