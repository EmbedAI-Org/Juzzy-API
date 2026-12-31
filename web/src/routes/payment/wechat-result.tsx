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

import { WechatPaymentResult } from '@/features/wallet/components/wechat-payment-result'

export const Route = createFileRoute('/payment/wechat-result')({
  component: WechatPaymentResultRoute,
})

function WechatPaymentResultRoute() {
  const search = new URLSearchParams(window.location.search)
  const tradeNo = (
    search.get('trade_no') ||
    search.get('out_trade_no') ||
    ''
  ).trim()
  return <WechatPaymentResult tradeNo={tradeNo} />
}
