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
// ============================================================================
// Wallet Type Definitions
// ============================================================================

/**
 * Generic API response
 */
export interface ApiResponse<T = unknown> {
  success?: boolean
  message?: string
  data?: T
}

/**
 * Standard API response types
 */
export type TopupInfoResponse = ApiResponse<TopupInfo>
export type RedemptionResponse = ApiResponse<number>
export type AmountResponse = ApiResponse<string>
export type PaymentResponse = ApiResponse<Record<string, unknown>> & {
  url?: string
}
export type StripePaymentResponse = ApiResponse<{ pay_link: string }>
export type AlipayPaymentResponse = ApiResponse<{
  trade_no: string
  pay_url: string
  pay_money: string
}>
export type AlipayStatusResponse = ApiResponse<{
  trade_no: string
  status: TopupStatus | 'failed'
}>
export type WechatPaymentResponse = ApiResponse<{
  trade_no: string
  code_url: string
  pay_money: string
  pay_money_fen?: number
  expires_at?: number
}>
export type WechatStatusResponse = ApiResponse<{
  trade_no: string
  status: TopupStatus | 'failed'
  expires_at?: number
}>
export type BankTransferReviewStatus = '' | 'pending' | 'approved' | 'rejected'
export interface BankTransferOrderView {
  pay_amount_fen: number
  review_status: BankTransferReviewStatus
  reject_reason?: string
  submitted_at: number
  reviewed_at?: number
  has_receipt: boolean
  receipt_original_name?: string
  receipt_mime?: string
  receipt_size?: number
  receipt_sha256?: string
  payer_company?: string
  payer_bank?: string
  bank_txn_no?: string
  invoice_title?: string
  tax_no?: string
  invoice_email?: string
  reviewed_by?: number
  review_remark?: string
}
export interface BankTransferReceiver {
  account_name: string
  bank_name: string
  account_number: string
  bank_code?: string
}
export interface BankTransferOrder {
  trade_no: string
  status: TopupStatus
  review_status: BankTransferReviewStatus
  reject_reason?: string
  pay_money: string
  pay_amount_fen?: number
  create_time: number
  complete_time?: number
  submitted_at?: number
  reviewed_at?: number
  submitted: boolean
  can_submit: boolean
  payer_company?: string
  payer_bank?: string
  bank_txn_no?: string
  invoice_title?: string
  tax_no?: string
  invoice_email?: string
  has_receipt?: boolean
  receipt_original_name?: string
  receipt_mime?: string
  receipt_size?: number
  receiver: BankTransferReceiver
  instructions?: string
}
export interface TopupActionRequest {
  trade_no: string
}
export interface TopupResumeResponseData {
  trade_no: string
  status: TopupStatus
  payment_method: string
  pay_url?: string
  code_url?: string
  expires_at?: number
}
export interface TopupCloseResponseData {
  trade_no: string
  status: TopupStatus
  payment_method?: string
}
export type TopupResumeResponse = ApiResponse<TopupResumeResponseData>
export type TopupCloseResponse = ApiResponse<TopupCloseResponseData>
export type BankTransferPayResponse = ApiResponse<BankTransferOrder>
export type BankTransferOrderResponse = ApiResponse<BankTransferOrder>
export type BankTransferSubmitResponse = ApiResponse<BankTransferOrder>
export type BankTransferPendingCountResponse = ApiResponse<number>
export interface BankTransferRequestRecord extends TopupRecord {
  username: string
  email: string
  bank_transfer?: BankTransferOrderView
}
export type BankTransferRequestListResponse = ApiResponse<{
  items: BankTransferRequestRecord[]
  total: number
}>
export interface BankTransferApproveRequest {
  trade_no: string
  received_amount: string
  bank_txn_no: string
  remark?: string
}
export interface BankTransferRejectRequest {
  trade_no: string
  reason: string
}
export type AffiliateCodeResponse = ApiResponse<string>
export type AffiliateTransferResponse = ApiResponse
export type CreemPaymentResponse = ApiResponse<{ checkout_url: string }>
export type WaffoPaymentResponse = ApiResponse<
  { payment_url?: string } | string
>
export type WaffoPancakePaymentResponse = ApiResponse<
  | {
      checkout_url?: string
      session_id?: string
      expires_at?: number | string
      order_id?: string
      // Self-service session token + expiry — surfaced by the backend so
      // future flows (refund / cancel from new-api's own UI) can use them
      // without re-issuing checkout. Not consumed by the current handler.
      token?: string
      token_expires_at?: number | string
    }
  | string
>

/**
 * Creem product configuration
 */
export interface CreemProduct {
  /** Product display name */
  name: string
  /** Creem product ID */
  productId: string
  /** Product price */
  price: number
  /** Quota amount to credit */
  quota: number
  /** Currency (USD or EUR) */
  currency: 'USD' | 'EUR'
}

/**
 * Creem payment request
 */
export interface CreemPaymentRequest {
  /** Creem product ID */
  product_id: string
  /** Payment method identifier */
  payment_method: 'creem'
}

/**
 * Payment method configuration
 */
export interface PaymentMethod {
  /** Display name of payment method */
  name: string
  /** Payment method type identifier */
  type: string
  /** Legacy optional color for UI display */
  color?: string
  /** Minimum topup amount for this payment method */
  min_topup?: number
  /** Optional react-icons component name or safe icon URL */
  icon?: string
}

/**
 * Waffo payment method configuration
 */
export interface WaffoPayMethod {
  /** Display name of payment method */
  name: string
  /** Optional icon path */
  icon?: string
  /** Waffo pay method type */
  payMethodType?: string
  /** Waffo pay method name */
  payMethodName?: string
}

/**
 * Topup configuration information
 */
export interface TopupInfo {
  /** Whether online topup is enabled */
  enable_online_topup: boolean
  /** Whether Alipay direct topup is enabled */
  enable_alipay_topup?: boolean
  /** Minimum topup amount for Alipay direct */
  alipay_min_topup?: number
  /** Whether WeChat Pay direct topup is enabled */
  enable_wechat_topup?: boolean
  /** Minimum topup amount for WeChat Pay direct */
  wechat_min_topup?: number
  /** Whether bank transfer topup is enabled */
  enable_bank_transfer_topup?: boolean
  /** Minimum topup amount for bank transfer */
  bank_transfer_min_topup?: number
  /** Whether the current user is eligible for bank transfer */
  bank_transfer_eligible?: boolean
  /** Stable reason code when the user is not eligible */
  bank_transfer_ineligible_reason?: string
  /** Whether Stripe topup is enabled */
  enable_stripe_topup: boolean
  /** Available payment methods */
  pay_methods: PaymentMethod[]
  /** Minimum topup amount for online topup */
  min_topup: number
  /** Minimum topup amount for Stripe */
  stripe_min_topup: number
  /** Preset amount options */
  amount_options: number[]
  /** Discount rates by amount */
  discount: Record<number, number>
  /** Optional topup link for purchasing codes */
  topup_link?: string
  /** Whether Creem topup is enabled */
  enable_creem_topup?: boolean
  /** Available Creem products */
  creem_products?: CreemProduct[]
  /** Whether Waffo topup is enabled */
  enable_waffo_topup?: boolean
  /** Available Waffo payment methods */
  waffo_pay_methods?: WaffoPayMethod[]
  /** Minimum topup amount for Waffo */
  waffo_min_topup?: number
  /** Whether Waffo Pancake topup is enabled */
  enable_waffo_pancake_topup?: boolean
  /** Minimum topup amount for Waffo Pancake */
  waffo_pancake_min_topup?: number
  /** Whether redemption code usage is enabled */
  enable_redemption?: boolean
  /** Whether compliance confirmation has been completed */
  payment_compliance_confirmed?: boolean
  /** Current compliance terms version */
  payment_compliance_terms_version?: string
}

/**
 * Preset amount option with optional discount
 */
export interface PresetAmount {
  /** Preset amount value */
  value: number
  /** Optional discount rate (0-1) */
  discount?: number
}

/**
 * Redemption code request
 */
export interface RedemptionRequest {
  /** Redemption code key */
  key: string
}

/**
 * Payment request parameters
 */
export interface PaymentRequest {
  /** Topup amount */
  amount: number
  /** Payment method identifier */
  payment_method: string
}

/**
 * Waffo payment request parameters
 */
export interface WaffoPaymentRequest {
  /** Topup amount */
  amount: number
  /** Optional server-side Waffo payment method index */
  pay_method_index?: number
}

/**
 * Waffo Pancake payment request parameters
 */
export interface WaffoPancakePaymentRequest {
  /** Topup amount */
  amount: number
}

/**
 * Amount calculation request
 */
export interface AmountRequest {
  /** Topup amount to calculate */
  amount: number
}

/**
 * Affiliate quota transfer request
 */
export interface AffiliateTransferRequest {
  /** Quota amount to transfer */
  quota: number
}

/**
 * User wallet data
 */
export interface UserWalletData {
  /** User ID */
  id: number
  /** Username */
  username: string
  /** Current quota balance */
  quota: number
  /** Total used quota */
  used_quota: number
  /** Total request count */
  request_count: number
  /** Affiliate quota (pending rewards) */
  aff_quota: number
  /** Total affiliate quota earned (historical) */
  aff_history_quota: number
  /** Number of successful affiliate invites */
  aff_count: number
  /** User group */
  group: string
}

/**
 * Topup record status
 */
export type TopupStatus =
  | 'success'
  | 'pending'
  | 'expired'
  | 'failed'
  | 'closed'

/**
 * 直连充值订单退款状态（支付宝 / 微信支付）
 */
export type RefundStatus =
  | ''
  | 'pending'
  | 'refunding'
  | 'refunded'
  | 'rejected'

/**
 * Topup billing record
 */
export interface TopupRecord {
  /** Record ID */
  id: number
  /** User ID */
  user_id: number
  /** Topup amount (quota) */
  amount: number
  /** Payment amount (actual money paid) */
  money: number
  /** Trade/order number */
  trade_no: string
  /** Payment method type */
  payment_method: string
  /** Creation timestamp */
  create_time: number
  /** Completion timestamp */
  complete_time?: number
  /** Payment status */
  status: TopupStatus
  /** Refund status */
  refund_status: RefundStatus
  /** Refund rejection reason */
  refund_reject_reason: string
  /** Refund application timestamp */
  refund_apply_time: number
  /** Refund completion timestamp */
  refund_time: number
  /** WeChat Pay transaction id */
  provider_trade_no?: string
  /** WeChat Pay amount in fen */
  pay_money_fen?: number
  /** Current merchant refund number */
  refund_no?: string
  /** Refund failure or abnormal reason */
  refund_fail_reason?: string
  /** Bank transfer order details when payment_method is bank_transfer */
  bank_transfer?: BankTransferOrderView
}

/**
 * Admin refund request record with current user information
 */
export interface RefundRequestRecord extends TopupRecord {
  username: string
  email: string
  user_quota: number
}

/**
 * Billing history response
 */
export interface BillingHistoryResponse {
  items: TopupRecord[]
  total: number
}

/**
 * Admin refund request list response data
 */
export interface RefundRequestListData {
  items: RefundRequestRecord[]
  total: number
}

export type RefundRequestListResponse = ApiResponse<RefundRequestListData>
export type RefundPendingCountResponse = ApiResponse<number>

/**
 * Complete order request (admin only)
 */
export interface CompleteOrderRequest {
  trade_no: string
  force?: boolean
}

export interface ApplyRefundRequest {
  trade_no: string
}

export interface ApproveRefundRequest {
  trade_no: string
  force?: boolean
}

export interface RejectRefundRequest {
  trade_no: string
  reason: string
}

export interface RefundActionData {
  trade_no: string
  refund_status: RefundStatus
  refund_quota?: number
  already_refunded?: boolean
}

export type RefundActionResponse = ApiResponse<RefundActionData>
