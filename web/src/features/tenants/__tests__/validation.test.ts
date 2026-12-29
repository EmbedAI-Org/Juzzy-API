import { describe, expect, it } from 'vitest'

import {
  ownerInvitationEmailSchema,
  settlementRuleSchema,
  tenantCreateSchema,
} from '../validation'

describe('tenant form validation', () => {
  const base = {
    code: 'acme',
    type: 'distributor' as const,
    name: 'Acme',
  }

  it('accepts prefix-generated domains and paired hosts', () => {
    expect(
      tenantCreateSchema.safeParse({
        ...base,
        prefix: 'acme',
        root_domain: 'example.com',
      }).success
    ).toBe(true)
    const paired = tenantCreateSchema.safeParse({
      ...base,
      site_host: 'acme.example.com',
      api_host: 'acme-api.example.com',
    })
    expect(paired.success).toBe(true)
    if (paired.success) {
      expect(paired.data.site_host).toBe('acme.example.com')
    }
  })

  it('accepts omitted domains in path mode and rejects single, identical hosts and invalid codes', () => {
    expect(tenantCreateSchema.safeParse(base).success).toBe(true)
    expect(
      tenantCreateSchema.safeParse({ ...base, site_host: 'acme.example.com' })
        .success
    ).toBe(false)
    expect(
      tenantCreateSchema.safeParse({
        ...base,
        site_host: 'acme.example.com',
        api_host: 'acme.example.com',
      }).success
    ).toBe(false)
    expect(tenantCreateSchema.safeParse({ ...base, code: 'A' }).success).toBe(
      false
    )
  })

  it('rejects a prefix ending with -api', () => {
    const result = tenantCreateSchema.safeParse({
      ...base,
      prefix: 'acme-api',
      root_domain: 'example.com',
    })
    expect(result.success).toBe(false)
  })
})

describe('settlement rule validation', () => {
  it('requires ratios totalling 10000 bps', () => {
    expect(
      settlementRuleSchema.safeParse({
        items: [{ beneficiary_id: 1, ratio_bps: 10000 }],
      }).success
    ).toBe(true)
    expect(
      settlementRuleSchema.safeParse({
        items: [{ beneficiary_id: 1, ratio_bps: 9999 }],
      }).success
    ).toBe(false)
  })

  it('requires type and code for a new beneficiary', () => {
    expect(
      settlementRuleSchema.safeParse({
        items: [{ ratio_bps: 10000 }],
      }).success
    ).toBe(false)
    expect(
      settlementRuleSchema.safeParse({
        items: [{ type: 'platform', code: 'platform', ratio_bps: 10000 }],
      }).success
    ).toBe(true)
  })
})

describe('owner invitation email validation', () => {
  it('accepts valid emails and rejects malformed ones', () => {
    expect(ownerInvitationEmailSchema.safeParse('owner@example.com').success).toBe(
      true
    )
    expect(ownerInvitationEmailSchema.safeParse('not-an-email').success).toBe(
      false
    )
  })
})
