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
import { createFileRoute } from '@tanstack/react-router'

import { AlipayPaymentPage } from '@/features/wallet/components/alipay-payment-page'

export const Route = createFileRoute('/payment/alipay')({
  component: AlipayPaymentRoute,
})

function AlipayPaymentRoute() {
  const search = new URLSearchParams(window.location.search)
  const hash = new URLSearchParams(window.location.hash.replace(/^#/, ''))
  return (
    <AlipayPaymentPage
      tradeNo={search.get('trade_no')?.trim() ?? ''}
      payUrl={hash.get('pay_url')?.trim() ?? ''}
    />
  )
}
