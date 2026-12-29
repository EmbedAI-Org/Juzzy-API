import { z } from 'zod'

export const tenantValidationMessageKeys = {
  code: 'Code must be 3-63 lowercase letters, digits or hyphens',
  hostname: 'Enter a valid hostname without scheme or path',
  nameRequired: 'Name is required',
  prefixSuffix: 'Prefix must not end with -api',
  prefixLabel: 'Prefix must be a single lowercase subdomain label',
  rootDomainInvalid: 'Invalid root domain',
  domainRequired: 'Provide a subdomain prefix or both site and API hosts',
  hostsTogether: 'Site and API hosts must be provided together',
  siteHostInvalid: 'Invalid site host',
  apiHostInvalid: 'Invalid API host',
  hostsDifferent: 'Site and API hosts must be different',
  beneficiaryRequired: 'At least one beneficiary is required',
  ratioTotal: 'Beneficiary ratios must total 10000 bps (currently {{total}})',
  beneficiaryFields: 'Each new beneficiary needs a type and code',
  emailRequired: 'Email is required',
  emailInvalid: 'Enter a valid email address',
  ownerUsernameRequired: 'Username is required',
  ownerUsernameAt: 'Username must not contain @',
  ownerUsernameSpace: 'Username must not contain spaces',
  ownerUsernameLong: 'Username must be at most 20 characters',
  passwordShort: 'Password must be at least 8 characters',
  passwordLong: 'Password is too long',
  invalidInput: 'Invalid input',
} as const

const tenantHostPattern =
  /^(?=.{1,253}$)([a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)(\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*$/i

export const tenantCodeSchema = z
  .string()
  .trim()
  .regex(/^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$/, tenantValidationMessageKeys.code)

export const tenantHostSchema = z
  .string()
  .trim()
  .regex(tenantHostPattern, tenantValidationMessageKeys.hostname)

export const tenantCreateSchema = z
  .object({
    code: tenantCodeSchema,
    type: z.enum(['distributor', 'compute_center']),
    name: z.string().trim().min(1, tenantValidationMessageKeys.nameRequired),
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
          message: tenantValidationMessageKeys.prefixSuffix,
        })
      }
      if (!/^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$/.test(value.prefix)) {
        ctx.addIssue({
          code: 'custom',
          path: ['prefix'],
          message: tenantValidationMessageKeys.prefixLabel,
        })
      }
      if (value.root_domain !== '') {
        const result = tenantHostSchema.safeParse(value.root_domain)
        if (!result.success) {
          ctx.addIssue({
            code: 'custom',
            path: ['root_domain'],
            message: result.error.issues[0]?.message ?? tenantValidationMessageKeys.rootDomainInvalid,
          })
        }
      }
      return
    }
    if (value.site_host === '' && value.api_host === '') {
      ctx.addIssue({
        code: 'custom',
        path: ['site_host'],
        message: tenantValidationMessageKeys.domainRequired,
      })
      return
    }
    if (value.site_host === '' || value.api_host === '') {
      ctx.addIssue({
        code: 'custom',
        path: ['site_host'],
        message: tenantValidationMessageKeys.hostsTogether,
      })
      return
    }
    const site = tenantHostSchema.safeParse(value.site_host)
    if (!site.success) {
      ctx.addIssue({
        code: 'custom',
        path: ['site_host'],
        message: site.error.issues[0]?.message ?? tenantValidationMessageKeys.siteHostInvalid,
      })
    }
    const api = tenantHostSchema.safeParse(value.api_host)
    if (!api.success) {
      ctx.addIssue({
        code: 'custom',
        path: ['api_host'],
        message: api.error.issues[0]?.message ?? tenantValidationMessageKeys.apiHostInvalid,
      })
    }
    if (
      value.site_host.toLowerCase() === value.api_host.toLowerCase()
    ) {
      ctx.addIssue({
        code: 'custom',
        path: ['api_host'],
        message: tenantValidationMessageKeys.hostsDifferent,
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
      .min(1, tenantValidationMessageKeys.beneficiaryRequired),
  })
  .superRefine((value, ctx) => {
    const total = value.items.reduce((sum, item) => sum + item.ratio_bps, 0)
    if (total !== 10000) {
      ctx.addIssue({
        code: 'custom',
        path: ['items'],
        message: tenantValidationMessageKeys.ratioTotal,
        params: { total },
      })
    }
    for (const item of value.items) {
      if (!item.beneficiary_id && (!item.type || !item.code)) {
        ctx.addIssue({
          code: 'custom',
          path: ['items'],
          message: tenantValidationMessageKeys.beneficiaryFields,
        })
      }
    }
  })

export type SettlementRuleValues = z.infer<typeof settlementRuleSchema>

export const ownerInvitationEmailSchema = z
  .string()
  .trim()
  .min(1, tenantValidationMessageKeys.emailRequired)
  .email(tenantValidationMessageKeys.emailInvalid)

export const ownerActivationPasswordSchema = z
  .string()
  .min(8, tenantValidationMessageKeys.passwordShort)
  .max(128, tenantValidationMessageKeys.passwordLong)

export const ownerAccountUsernameSchema = z
  .string()
  .trim()
  .min(1, tenantValidationMessageKeys.ownerUsernameRequired)
  .refine(
    (value) => !value.includes('@'),
    tenantValidationMessageKeys.ownerUsernameAt
  )
  .refine(
    (value) => !/\s/.test(value),
    tenantValidationMessageKeys.ownerUsernameSpace
  )
  .refine(
    (value) => [...value].length <= 20,
    tenantValidationMessageKeys.ownerUsernameLong
  )


type Translate = (key: string, options?: Record<string, unknown>) => string

/**
 * Validation messages are English source keys in the locale files. Callers
 * render them through t() so the tenant forms follow the active language.
 */
export function translateTenantValidationIssue(
  issue: { message?: string; params?: Record<string, unknown> } | undefined,
  t: Translate
): string {
  if (!issue?.message) return t(tenantValidationMessageKeys.invalidInput)
  return t(issue.message, issue.params)
}
