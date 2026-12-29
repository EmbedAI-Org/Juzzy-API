import { z } from 'zod'

const tenantHostPattern =
  /^(?=.{1,253}$)([a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)(\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*$/i

export const tenantCodeSchema = z
  .string()
  .trim()
  .regex(/^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$/, 'Code must be 3-63 lowercase letters, digits or hyphens')

export const tenantHostSchema = z
  .string()
  .trim()
  .regex(tenantHostPattern, 'Enter a valid hostname without scheme or path')

export const tenantCreateSchema = z
  .object({
    code: tenantCodeSchema,
    type: z.enum(['distributor', 'compute_center']),
    name: z.string().trim().min(1, 'Name is required'),
    platform_name: z.string().trim().optional().default(''),
    logo_url: z.string().trim().optional().default(''),
    prefix: z.string().trim().optional().default(''),
    root_domain: z.string().trim().optional().default(''),
    site_host: z.string().trim().optional().default(''),
    api_host: z.string().trim().optional().default(''),
  })
  .superRefine((value, ctx) => {
    if (value.prefix !== '') {
      if (value.prefix.endsWith('-api')) {
        ctx.addIssue({
          code: 'custom',
          path: ['prefix'],
          message: 'Prefix must not end with -api',
        })
      }
      if (!/^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$/.test(value.prefix)) {
        ctx.addIssue({
          code: 'custom',
          path: ['prefix'],
          message: 'Prefix must be a single lowercase subdomain label',
        })
      }
      if (value.root_domain !== '') {
        const result = tenantHostSchema.safeParse(value.root_domain)
        if (!result.success) {
          ctx.addIssue({
            code: 'custom',
            path: ['root_domain'],
            message: result.error.issues[0]?.message ?? 'Invalid root domain',
          })
        }
      }
      return
    }
    if (value.site_host === '' && value.api_host === '') {
      ctx.addIssue({
        code: 'custom',
        path: ['site_host'],
        message: 'Provide a subdomain prefix or both site and API hosts',
      })
      return
    }
    if (value.site_host === '' || value.api_host === '') {
      ctx.addIssue({
        code: 'custom',
        path: ['site_host'],
        message: 'Site and API hosts must be provided together',
      })
      return
    }
    const site = tenantHostSchema.safeParse(value.site_host)
    if (!site.success) {
      ctx.addIssue({
        code: 'custom',
        path: ['site_host'],
        message: site.error.issues[0]?.message ?? 'Invalid site host',
      })
    }
    const api = tenantHostSchema.safeParse(value.api_host)
    if (!api.success) {
      ctx.addIssue({
        code: 'custom',
        path: ['api_host'],
        message: api.error.issues[0]?.message ?? 'Invalid API host',
      })
    }
    if (
      value.site_host.toLowerCase() === value.api_host.toLowerCase()
    ) {
      ctx.addIssue({
        code: 'custom',
        path: ['api_host'],
        message: 'Site and API hosts must be different',
      })
    }
  })

export type TenantCreateValues = z.infer<typeof tenantCreateSchema>

export const settlementRuleSchema = z
  .object({
    items: z
      .array(
        z.object({
          beneficiary_id: z.number().int().positive().optional(),
          type: z.string().trim().min(1).optional(),
          code: z.string().trim().min(1).optional(),
          tenant_id: z.number().int().optional(),
          investor_ref: z.string().optional(),
          ratio_bps: z.number().int().min(0).max(10000),
        })
      )
      .min(1, 'At least one beneficiary is required'),
  })
  .superRefine((value, ctx) => {
    const total = value.items.reduce((sum, item) => sum + item.ratio_bps, 0)
    if (total !== 10000) {
      ctx.addIssue({
        code: 'custom',
        path: ['items'],
        message: `Beneficiary ratios must total 10000 bps (currently ${total})`,
      })
    }
    for (const item of value.items) {
      if (!item.beneficiary_id && (!item.type || !item.code)) {
        ctx.addIssue({
          code: 'custom',
          path: ['items'],
          message: 'Each new beneficiary needs a type and code',
        })
      }
    }
  })

export type SettlementRuleValues = z.infer<typeof settlementRuleSchema>

export const ownerInvitationEmailSchema = z
  .string()
  .trim()
  .min(1, 'Email is required')
  .email('Enter a valid email address')

export const ownerActivationPasswordSchema = z
  .string()
  .min(8, 'Password must be at least 8 characters')
  .max(128, 'Password is too long')
