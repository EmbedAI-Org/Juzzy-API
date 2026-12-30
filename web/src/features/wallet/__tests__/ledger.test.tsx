import { cleanup, render, screen } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { afterEach, beforeEach, expect, it } from 'vitest'

import { formatQuota } from '@/lib/format'

import { WalletLedgerCard } from '../components/wallet-ledger-card'

const i18n = createInstance()

beforeEach(async () => {
  await i18n.use(initReactI18next).init({
    lng: 'en',
    nsSeparator: false,
    resources: {
      en: {
        translation: {
          'Funding Ledger': 'Funding Ledger',
          'Manual Compensation': 'Manual Compensation',
          Credited: 'Credited',
          'Auto Debt Offset': 'Auto Debt Offset',
          'Wallet Net': 'Wallet Net',
          Time: 'Time',
          Type: 'Type',
          Source: 'Source',
        },
      },
    },
  })
})

afterEach(() => {
  cleanup()
})

it('shows the signed quota_delta returned by the funding ledger API', async () => {
  render(
    <I18nextProvider i18n={i18n}>
      <WalletLedgerCard
        items={[
          {
            id: 1,
            action_type: 'compensation',
            source_type: 'manual_compensation',
            quota_delta: 5000,
            created_at: 1700000000,
          },
        ]}
        total={1}
        page={1}
        pageSize={10}
        onPageChange={() => undefined}
      />
    </I18nextProvider>
  )

  const formatted = formatQuota(5000)
  expect(formatted).not.toBe(formatQuota(0))
  expect(screen.getAllByText(formatted).length).toBeGreaterThanOrEqual(2)
})
