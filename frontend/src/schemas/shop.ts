import { z } from 'zod';

// A plan as the panel edits it. The server mints the id, so a form never sends one.
export const ShopPlanSchema = z.object({
  id: z.string(),
  category: z.string(),
  trafficGb: z.number(),
  days: z.number(),
  price: z.number(),
  disabled: z.boolean(),
});

export type ShopPlan = z.infer<typeof ShopPlanSchema>;

// The shop settings the bot reads, without the plans: a plan is saved on its own.
export const ShopSettingsSchema = z.object({
  enable: z.boolean(),
  cardNumber: z.string(),
  cardHolder: z.string(),
  inboundIds: z.array(z.number().int()),
  walletEnable: z.boolean(),
  minTopup: z.number(),
  cashbackPercent: z.number(),
});

export type ShopSettings = z.infer<typeof ShopSettingsSchema>;

// One wallet charge request in the panel's queue.
export const ShopTopupSchema = z.object({
  id: z.number(),
  tgUserId: z.number(),
  amount: z.number(),
  receiptFileId: z.string().optional(),
  status: z.string(),
  createdAt: z.number().optional(),
});

export type ShopTopup = z.infer<typeof ShopTopupSchema>;

// The numbers behind the page's summary cards.
export const ShopStatsSchema = z.object({
  orders: z.number(),
  pending: z.number(),
  approved: z.number(),
  rejected: z.number(),
  revenue: z.number(),
  plans: z.number(),
  activePlans: z.number(),
  categories: z.number(),
});

export type ShopStats = z.infer<typeof ShopStatsSchema>;

// One order in the panel's list; the panel only reads it.
export const ShopOrderSchema = z.object({
  id: z.number(),
  tgUserId: z.number(),
  planId: z.string().optional(),
  planTitle: z.string().optional(),
  trafficGb: z.number().optional(),
  days: z.number().optional(),
  price: z.number(),
  email: z.string().optional(),
  status: z.string(),
  createdAt: z.number().optional(),
});

export type ShopOrder = z.infer<typeof ShopOrderSchema>;

// Server data can miss a field; fill the gaps before the strict schema sees it.
export function parseShopSettings(raw: unknown): ShopSettings {
  const value = (raw ?? {}) as Partial<ShopSettings>;
  return ShopSettingsSchema.parse({
    enable: Boolean(value.enable),
    cardNumber: value.cardNumber ?? '',
    cardHolder: value.cardHolder ?? '',
    inboundIds: (value.inboundIds ?? []).map((id) => Number(id)),
    walletEnable: Boolean(value.walletEnable),
    minTopup: Number(value.minTopup ?? 0),
    cashbackPercent: Number(value.cashbackPercent ?? 0),
  });
}

export function parseShopTopups(raw: unknown): ShopTopup[] {
  if (!Array.isArray(raw)) return [];
  return raw.flatMap((row) => {
    const value = (row ?? {}) as Record<string, unknown>;
    const parsed = ShopTopupSchema.safeParse({
      ...value,
      id: Number(value.id ?? 0),
      tgUserId: Number(value.tgUserId ?? 0),
      amount: Number(value.amount ?? 0),
      createdAt:
        value.createdAt === undefined || value.createdAt === null
          ? undefined
          : Number(value.createdAt),
    });
    return parsed.success ? [parsed.data] : [];
  });
}

export function parseShopPlans(raw: unknown): ShopPlan[] {
  if (!Array.isArray(raw)) return [];
  return raw.flatMap((row) => {
    const value = (row ?? {}) as Record<string, unknown>;
    const id = String(value.id ?? '');
    if (!id) return [];
    return [
      ShopPlanSchema.parse({
        id,
        category: String(value.category ?? ''),
        trafficGb: Number(value.trafficGb ?? 0),
        days: Number(value.days ?? 0),
        price: Number(value.price ?? 0),
        disabled: Boolean(value.disabled),
      }),
    ];
  });
}

export function parseShopStats(raw: unknown): ShopStats {
  const value = (raw ?? {}) as Record<string, unknown>;
  return ShopStatsSchema.parse({
    orders: Number(value.orders ?? 0),
    pending: Number(value.pending ?? 0),
    approved: Number(value.approved ?? 0),
    rejected: Number(value.rejected ?? 0),
    revenue: Number(value.revenue ?? 0),
    plans: Number(value.plans ?? 0),
    activePlans: Number(value.activePlans ?? 0),
    categories: Number(value.categories ?? 0),
  });
}

export function parseShopOrders(raw: unknown): ShopOrder[] {
  if (!Array.isArray(raw)) return [];
  return raw.flatMap((row) => {
    const value = (row ?? {}) as Record<string, unknown>;
    const parsed = ShopOrderSchema.safeParse({
      ...value,
      id: Number(value.id ?? 0),
      tgUserId: Number(value.tgUserId ?? 0),
      price: Number(value.price ?? 0),
      trafficGb:
        value.trafficGb === undefined || value.trafficGb === null
          ? undefined
          : Number(value.trafficGb),
      days: value.days === undefined || value.days === null ? undefined : Number(value.days),
      createdAt:
        value.createdAt === undefined || value.createdAt === null
          ? undefined
          : Number(value.createdAt),
    });
    return parsed.success ? [parsed.data] : [];
  });
}
