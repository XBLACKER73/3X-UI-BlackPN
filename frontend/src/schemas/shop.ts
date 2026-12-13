import { z } from 'zod';

// A plan as the panel edits it. The id is built on save, so it stays optional.
export const ShopPlanSchema = z.object({
  id: z.string().optional(),
  category: z.string().optional(),
  trafficGb: z
    .number()
    .int('pages.shop.errTraffic')
    .min(1, 'pages.shop.errTraffic')
    .max(10000, 'pages.shop.errTraffic'),
  days: z
    .number()
    .int('pages.shop.errDays')
    .min(1, 'pages.shop.errDays')
    .max(3650, 'pages.shop.errDays'),
  price: z
    .number()
    .int('pages.shop.errPrice')
    .min(0, 'pages.shop.errPrice')
    .max(Number.MAX_SAFE_INTEGER, 'pages.shop.errPrice'),
});

export type ShopPlan = z.infer<typeof ShopPlanSchema>;

// Existing settings may contain numbers outside the current input limits. Keep
// them readable so the administrator can correct them before the next save.
const ShopPlanReadSchema = ShopPlanSchema.extend({
  trafficGb: z.number(),
  days: z.number(),
  price: z.number(),
});

// The shop settings the bot reads, with the plans decoded.
export const ShopConfigSchema = z.object({
  enable: z.boolean(),
  cardNumber: z.string(),
  cardHolder: z.string(),
  inboundIds: z.array(z.number().int()),
  plans: z.array(ShopPlanReadSchema),
});

export type ShopConfig = z.infer<typeof ShopConfigSchema>;

// Saving an enabled shop needs a card, a sale inbound and one plan; a disabled
// shop may stay empty. Every message is a translation key the page resolves.
export const ShopConfigInputSchema = ShopConfigSchema.extend({
  plans: z.array(ShopPlanSchema),
}).superRefine((cfg, ctx) => {
  if (!cfg.enable) {
    return;
  }
  if (cfg.cardNumber.trim() === '') {
    ctx.addIssue({ code: 'custom', path: ['cardNumber'], message: 'pages.shop.errCardNumber' });
  }
  if (cfg.cardHolder.trim() === '') {
    ctx.addIssue({ code: 'custom', path: ['cardHolder'], message: 'pages.shop.errCardHolder' });
  }
  if (cfg.inboundIds.length === 0) {
    ctx.addIssue({ code: 'custom', path: ['inboundIds'], message: 'pages.shop.errInbound' });
  }
  if (cfg.plans.length === 0) {
    ctx.addIssue({ code: 'custom', path: ['plans'], message: 'pages.shop.errPlan' });
  }
});

// One order in the panel's list; the panel only reads it.
export const ShopOrderSchema = z.object({
  id: z.number(),
  tgUserId: z.number(),
  planId: z.string().optional(),
  planTitle: z.string().optional(),
  trafficGb: z.number().optional(),
  days: z.number().optional(),
  price: z.number(),
  cardNumber: z.string().optional(),
  cardHolder: z.string().optional(),
  email: z.string().optional(),
  status: z.string(),
  createdAt: z.number().optional(),
});

export type ShopOrder = z.infer<typeof ShopOrderSchema>;

// Server data can miss a field; fill the gaps before the strict schema sees it.
export function parseShopConfig(raw: unknown): ShopConfig {
  const value = (raw ?? {}) as Partial<ShopConfig>;
  return ShopConfigSchema.parse({
    enable: Boolean(value.enable),
    cardNumber: value.cardNumber ?? '',
    cardHolder: value.cardHolder ?? '',
    inboundIds: (value.inboundIds ?? []).map((id) => Number(id)),
    plans: (value.plans ?? []).map((plan) => ({
      id: plan.id ?? '',
      category: plan.category ?? '',
      trafficGb: Number(plan.trafficGb ?? 0),
      days: Number(plan.days ?? 0),
      price: Number(plan.price ?? 0),
    })),
  });
}
