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
type Translate = (key: string) => string

export const TENANT_TYPE_LABELS: Record<string, string> = {
  platform: 'Platform',
  distributor: 'Distributor',
  compute_center: 'Compute Center',
  investor: 'Investor',
}

export function tenantTypeLabel(t: Translate, type: string): string {
  const key = TENANT_TYPE_LABELS[type]
  return key ? t(key) : type
}

export const beneficiaryTypeLabel = tenantTypeLabel

export const DOMAIN_PURPOSE_LABELS: Record<string, string> = {
  site: 'Site',
  api: 'API',
}

export function domainPurposeLabel(t: Translate, purpose: string): string {
  const key = DOMAIN_PURPOSE_LABELS[purpose]
  return key ? t(key) : purpose
}

export const DOMAIN_STATUS_LABELS: Record<string, string> = {
  pending: 'Pending verification',
  active: 'Active',
  grace: 'Grace period',
  retired: 'Retired',
  released: 'Released domain',
}

export function domainStatusLabel(t: Translate, status: string): string {
  const key = DOMAIN_STATUS_LABELS[status]
  return key ? t(key) : status
}

export const SETTING_LABELS: Record<string, string> = {
  'brand.platform_name': 'Platform Name',
  'brand.logo_url': 'Logo URL',
  'brand.footer_html': 'Footer HTML',
  'brand.about': 'About',
  'brand.home_page_content': 'Home Page Content',
  'brand.docs_link': 'Docs Link',
  'brand.user_agreement': 'User Agreement',
  'brand.privacy_policy': 'Privacy Policy',
  'login.password_login_enabled': 'Password Login',
  'login.register_enabled': 'Registration Enabled',
  'login.password_register_enabled': 'Password Registration',
  'email.email_verification_enabled': 'Email Verification',
  'console.announcements': 'Announcements',
  'console.announcements_enabled': 'Announcements Enabled',
  'console.faq': 'FAQ',
  'console.faq_enabled': 'FAQ Enabled',
  'navigation.header_nav_modules': 'Header Navigation Modules',
  'navigation.sidebar_modules_admin': 'Admin Sidebar Modules',
  'feature.data_export_enabled': 'Data Export',
  'feature.drawing_enabled': 'Drawing',
  'security.turnstile_enabled': 'Turnstile Verification',
  'deployment.io_net_api_key_configured': 'IO.NET API Key Configured',
  'oauth.github_client_id': 'GitHub Client ID',
  'oauth.github_client_secret': 'GitHub Client Secret',
  'payment.epay_key': 'EPay Key',
  'payment.stripe_secret': 'Stripe Secret',
  'email.smtp_token': 'SMTP Token',
  'worker.valid_key': 'Worker Valid Key',
  'plugin.secret': 'Plugin Secret',
  'security.turnstile_secret': 'Turnstile Secret',
}

export function tenantSettingLabel(t: Translate, key: string): string {
  const label = SETTING_LABELS[key]
  return label ? t(label) : key
}

export function tenantModelStatusLabel(t: Translate, status: string): string {
  switch (status) {
    case 'listed':
      return t('Listed')
    case 'hidden':
      return t('Hidden')
    case 'delisted':
      return t('Delisted')
    default:
      return status
  }
}
