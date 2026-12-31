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
import { useAlipayOrderStatus } from '../hooks/use-alipay-order-status'
import { DirectPaymentResult } from './direct-payment-result'

interface AlipayPaymentResultProps {
  tradeNo: string
}

/**
 * 支付宝支付结果页：支付成功后倒计时 10 秒自动关闭标签页，无法关闭时跳回钱包页。
 */
export function AlipayPaymentResult(props: AlipayPaymentResultProps) {
  const valid = Boolean(props.tradeNo)
  const status = useAlipayOrderStatus(valid ? props.tradeNo : '')
  return (
    <DirectPaymentResult
      tradeNo={props.tradeNo}
      status={status}
      successMessageType='alipay-payment-success'
    />
  )
}
