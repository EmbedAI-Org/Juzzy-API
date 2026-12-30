import { cleanup, render, screen } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { afterEach, beforeEach, expect, it } from 'vitest'

import { RedemptionsPrimaryButtons } from '../redemptions-primary-buttons'
import { RedemptionsProvider } from '../redemptions-provider'

const i18n = createInstance()

beforeEach(async () => {
  await i18n.use(initReactI18next).init({
    lng: 'en',
    nsSeparator: false,
    resources: {
      en: {
        translation: {
          'Create Code': 'Create Code',
          'Delete Invalid': 'Delete Invalid',
        },
      },
    },
  })
})

afterEach(() => {
  cleanup()
})

it('removes the legacy free redemption-code creation entry', () => {
  render(
    <I18nextProvider i18n={i18n}>
      <RedemptionsProvider>
        <RedemptionsPrimaryButtons />
      </RedemptionsProvider>
    </I18nextProvider>
  )
  expect(screen.queryByRole('button', { name: 'Create Code' })).toBeNull()
  expect(
    screen.getByRole('button', { name: 'Delete Invalid' })
  ).toBeVisible()
})
