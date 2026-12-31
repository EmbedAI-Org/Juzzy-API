import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

import { describe, expect, it } from 'vitest'

import {
  DOMAIN_PURPOSE_LABELS,
  DOMAIN_STATUS_LABELS,
  SETTING_LABELS,
  TENANT_TYPE_LABELS,
} from '../labels'
import {
  tenantValidationMessageKeys,
  translateTenantValidationIssue,
} from '../validation'

const here = path.dirname(fileURLToPath(import.meta.url))
const webRoot = path.resolve(here, '../../../..')
const localesDir = path.join(webRoot, 'src/i18n/locales')
const tenantsDir = path.resolve(here, '..')

const locales = ['en', 'fr', 'ja', 'ru', 'vi', 'zh-TW', 'zh'] as const

function loadLocale(locale: string): Record<string, string> {
  const raw = fs.readFileSync(path.join(localesDir, `${locale}.json`), 'utf8')
  return JSON.parse(raw).translation as Record<string, string>
}

function collectTKeys(filePath: string, keys: Set<string>): void {
  const source = fs.readFileSync(filePath, 'utf8')
  const pattern = /\bt\(\s*(['"])((?:\\.|(?!\1).)*)\1/g
  for (const match of source.matchAll(pattern)) {
    if (!match[2].includes('\\')) keys.add(match[2])
  }
}

function collectFileKeys(directory: string, keys: Set<string>): void {
  for (const entry of fs.readdirSync(directory, { withFileTypes: true })) {
    const entryPath = path.join(directory, entry.name)
    if (entry.isDirectory()) {
      if (entry.name !== '__tests__') collectFileKeys(entryPath, keys)
    } else if (/\.(ts|tsx)$/.test(entry.name)) {
      collectTKeys(entryPath, keys)
    }
  }
}

function tenantPageKeys(): string[] {
  const keys = new Set<string>()
  collectFileKeys(tenantsDir, keys)
  collectTKeys(
    path.join(webRoot, 'src/hooks/use-sidebar-data.ts'),
    keys
  )
  collectTKeys(
    path.join(
      webRoot,
      'src/features/auth/sign-in/components/user-auth-form.tsx'
    ),
    keys
  )
  for (const group of [
    TENANT_TYPE_LABELS,
    DOMAIN_PURPOSE_LABELS,
    DOMAIN_STATUS_LABELS,
    SETTING_LABELS,
  ]) {
    for (const key of Object.values(group)) keys.add(key)
  }
  for (const key of Object.values(tenantValidationMessageKeys)) keys.add(key)
  return [...keys].sort()
}

describe('tenant page i18n coverage', () => {
  const keys = tenantPageKeys()

  it('has every tenant page message in all locale files', () => {
    const missing: string[] = []
    for (const locale of locales) {
      const translations = loadLocale(locale)
      for (const key of keys) {
        if (typeof translations[key] !== 'string' || translations[key] === '') {
          missing.push(`${locale}: ${key}`)
        }
      }
    }
    expect(missing).toEqual([])
  })

  it('provides the required Chinese tenant terms', () => {
    const zh = loadLocale('zh')
    expect(zh['Tenant Code']).toBe('租户编号')
    expect(zh['Platform Name']).toBe('平台名称')
    expect(zh['Root domain']).toBe('根域名')
    expect(zh['Site host']).toBe('站点域名')
    expect(zh['API host']).toBe('API 域名')
    expect(zh['Distributor']).toBe('分销租户')
    expect(zh['Compute Center']).toBe('算力中心')
    expect(zh['Platform']).toBe('平台')
    expect(zh['Tenant Owner']).toBe('租户负责人')
    expect(zh['Quota (quota)']).toBe('额度（quota）')
    expect(zh['Fee (CNY)']).toBe('费用（CNY）')
    expect(zh['Consumption Fee (CNY)']).toBe('消费费用（CNY）')
    expect(zh['Commissionable Fee (CNY)']).toBe('可分成费用（CNY）')
    expect(zh['Payable Fee (CNY)']).toBe('应付费用（CNY）')
    expect(zh['Remaining Quota (quota)']).toBe('剩余额度（quota）')
    expect(zh['Used Quota (quota)']).toBe('已用额度（quota）')
  })

  it('translates validation issues including their params', () => {
    const zh = loadLocale('zh')
    const t = (key: string, options?: Record<string, unknown>) =>
      (zh[key] ?? key).replaceAll(
        /\{\{(\w+)\}\}/g,
        (_, name: string) => String(options?.[name] ?? '')
      )
    expect(
      translateTenantValidationIssue(
        {
          message: tenantValidationMessageKeys.ratioTotal,
          params: { total: 9000 },
        },
        t
      )
    ).toBe('受益人比例合计必须为 10000 个基点（当前为 9000）')
    expect(
      translateTenantValidationIssue(
        { message: tenantValidationMessageKeys.code },
        t
      )
    ).toBe('租户编号必须为 3-63 位小写字母、数字或连字符')
  })
})
