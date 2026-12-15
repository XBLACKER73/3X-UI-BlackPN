import { z } from 'zod';

// A plan as the panel edits it. The server mints the id, so a form never sends one.
export const ShopPlanSchema = z.object({
  id: z.string(),
  category: z.string(),
  trafficGb: z.number(),
  days: z.number(),
  price: z.number(),
  disabled: z.boolean(),
  // Stock caps how many copies may be sold; 0 is unlimited.
  stock: z.number().int().nonnegative(),
  // PerBuyer caps how many copies one buyer may hold; 0 is unlimited.
  perBuyer: z.number().int().nonnegative(),
  // The sell window: 0 is an open side, so a plan with both zero sells always.
  sellFrom: z.number().int().nonnegative().optional(),
  sellUntil: z.number().int().nonnegative().optional(),
  // A short selling line the buyer reads under the plan.
  note: z.string().optional(),
});

export type ShopPlan = z.infer<typeof ShopPlanSchema>;

// One quick package button on the bot's pay-as-you-go screen.
export const ShopPaygPresetSchema = z.object({
  gb: z.number().int().positive(),
  days: z.number().int().positive(),
});

export type ShopPaygPreset = z.infer<typeof ShopPaygPresetSchema>;

// The shop settings the bot reads, without the plans: a plan is saved on its own.
export const ShopSettingsSchema = z.object({
  enable: z.boolean(),
  cardNumber: z.string(),
  cardHolder: z.string(),
  inboundIds: z.array(z.number().int()),
  walletEnable: z.boolean(),
  minTopup: z.number(),
  cashbackPercent: z.number(),
  walletAutoDeliver: z.boolean(),
  lowStockThreshold: z.number().int().nonnegative(),
  blockedBuyers: z.array(z.number().int()),
  trialEnable: z.boolean(),
  trialTrafficGb: z.number().int().nonnegative(),
  trialDays: z.number().int().nonnegative(),
  renewEnable: z.boolean(),
  renewMode: z.enum(['add', 'reset']),
  // A referral pays the inviter from the wallet, so the two travel together.
  referralEnable: z.boolean(),
  referralMode: z.enum(['percent', 'fixed', 'both']),
  referralPercent: z.number().int().min(0).max(100),
  referralFixed: z.number().int().nonnegative(),
  referralNewUserCredit: z.number().int().nonnegative(),
  // Reminders warn a buyer before the traffic or the time runs out.
  reminderEnable: z.boolean(),
  reminderTrafficPercent: z.number().int().min(0).max(99),
  reminderExpiryDays: z.number().int().min(0).max(60),
  // A repeat buyer pays less once they hold this many approved orders.
  loyaltyEnable: z.boolean(),
  loyaltyOrders: z.number().int().min(0).max(1000),
  loyaltyPercent: z.number().int().min(0).max(90),
  // A deposit bonus pays extra balance on an approved charge, from a minimum up
  // to a cap.
  topupBonusPercent: z.number().int().min(0).max(100),
  topupBonusMin: z.number().int().min(0),
  topupBonusMax: z.number().int().min(0),
  // An order that never got its receipt is cancelled after this many hours; 0
  // keeps it open forever.
  unpaidHours: z.number().int().min(0).max(720),
  receiptNudgeMinutes: z.number().int().min(0).max(1440),
  // The channel gate makes membership a condition of ordering.
  channelGateEnable: z.boolean(),
  channelGateId: z.string(),
  channelGateLink: z.string(),
  // The storewide sale runs between two optional timestamps.
  saleEnable: z.boolean(),
  salePercent: z.number().int().min(0).max(90),
  saleStartsAt: z.number().int().min(0),
  saleEndsAt: z.number().int().min(0),
  // The payment note and the support link are optional extras on the checkout.
  paymentNote: z.string(),
  supportLink: z.string(),
  topupPresets: z.array(z.number().int()),
  // The canned notes an admin can attach when refusing an order, and the ones
  // that ride with a delivery.
  rejectReasons: z.array(z.string()),
  deliverNotes: z.array(z.string()),
  feedbackEnable: z.boolean(),
  feedbackDelayHours: z.number().int().min(0).max(720),
  // The daily summary goes to the admins at this hour of the server clock.
  reportEnable: z.boolean(),
  reportHour: z.number().int().min(0).max(23),
  // Pay as you go: base fee plus per-GB and per-day rates, rounded up to a step.
  // Zero means no rounding or no per-buyer limit, matching the service.
  paygEnable: z.boolean(),
  paygBasePrice: z.number(),
  paygPricePerGb: z.number(),
  paygPricePerDay: z.number(),
  paygRoundTo: z.number(),
  paygMinGb: z.number().int(),
  paygMaxGb: z.number().int(),
  paygGbStep: z.number().int(),
  paygMinDays: z.number().int(),
  paygMaxDays: z.number().int(),
  paygDayStep: z.number().int(),
  paygPerBuyer: z.number().int(),
  paygPresets: z.array(ShopPaygPresetSchema),
  paygNote: z.string(),
  brandName: z.string(),
  brandTagline: z.string(),
  termsEnable: z.boolean(),
  termsText: z.string(),
  addExistingEnable: z.boolean(),
  addExistingUsernameEnable: z.boolean(),
  adEnable: z.boolean(),
  adText: z.string(),
  adButtonText: z.string(),
  adButtonUrl: z.string(),
  expiredCleanupEnable: z.boolean(),
  expiredCleanupDays: z.number().int().min(0).max(3650),
});

// One volume slice of a per-GB rate; upToGb is cumulative and 0 means the rest.
export const PaygTierSchema = z.object({
  upToGb: z.number().int().min(0),
  pricePerGb: z.number().int().min(0),
});

export type PaygTier = z.infer<typeof PaygTierSchema>;

// A usage-based PayG rate matched against a panel, group or inbound.
export const PaygRateSchema = z.object({
  key: z.string(),
  title: z.string().optional(),
  panelServerId: z.string().optional(),
  groupName: z.string().optional(),
  inboundId: z.number().int().min(0).optional(),
  pricePerGb: z.number().int().min(0),
  pricePerDay: z.number().int().min(0),
  pricePerExtraUser: z.number().int().min(0),
  tiers: z.array(PaygTierSchema).optional(),
});

export type PaygRate = z.infer<typeof PaygRateSchema>;

export const UsagePaygSettingsSchema = z.object({
  enabled: z.boolean(),
  rates: z.array(PaygRateSchema),
  maxServicesPerUser: z.number().int().min(1).max(1000),
  panelServerId: z.string(),
  cycleSeconds: z.number().int().min(1).max(86400),
  lowBalanceThreshold: z.number().int().min(0),
});

export type UsagePaygSettings = z.infer<typeof UsagePaygSettingsSchema>;

export const UsagePaygSubscriptionSchema = z.object({
  id: z.number(),
  tgUserId: z.number(),
  email: z.string(),
  inboundIds: z.string().optional(),
  groupName: z.string().optional(),
  panelServerId: z.string().optional(),
  rateKey: z.string().optional(),
  status: z.string(),
  provisionedAt: z.number().optional(),
  lastBilledAt: z.number().optional(),
  lastTrafficBytes: z.number().optional(),
  lastExtraUsers: z.number().optional(),
  suspendedAt: z.number().optional(),
  createdAt: z.number().optional(),
  updatedAt: z.number().optional(),
});

export type UsagePaygSubscription = z.infer<typeof UsagePaygSubscriptionSchema>;

export const UsagePaygInvoiceSchema = z.object({
  id: z.number(),
  serviceId: z.number(),
  tgUserId: z.number(),
  email: z.string().optional(),
  periodStart: z.number().optional(),
  periodEnd: z.number().optional(),
  trafficBytes: z.number().optional(),
  extraUsers: z.number().optional(),
  days: z.number().optional(),
  amount: z.number().optional(),
  charged: z.number().optional(),
  balanceAfter: z.number().optional(),
  suspended: z.boolean().optional(),
  createdAt: z.number().optional(),
});

export type UsagePaygInvoice = z.infer<typeof UsagePaygInvoiceSchema>;

export function parseUsagePaygSettings(raw: unknown): UsagePaygSettings {
  const value = (raw ?? {}) as Record<string, unknown>;
  const rates = Array.isArray(value.rates) ? value.rates : [];
  return UsagePaygSettingsSchema.parse({
    enabled: Boolean(value.enabled),
    maxServicesPerUser: Math.max(1, Math.min(1000, Number(value.maxServicesPerUser ?? 5) || 5)),
    panelServerId: String(value.panelServerId ?? ''),
    cycleSeconds: Math.max(1, Math.min(86400, Number(value.cycleSeconds ?? 600) || 600)),
    lowBalanceThreshold: Math.max(0, Number(value.lowBalanceThreshold ?? 0) || 0),
    rates: rates.map((entry) => {
      const row = (entry ?? {}) as Record<string, unknown>;
      return {
        key: String(row.key ?? ''),
        title: row.title ? String(row.title) : undefined,
        panelServerId: row.panelServerId ? String(row.panelServerId) : undefined,
        groupName: row.groupName ? String(row.groupName) : undefined,
        inboundId: row.inboundId ? Number(row.inboundId) : undefined,
        pricePerGb: Number(row.pricePerGb ?? 0) || 0,
        pricePerDay: Number(row.pricePerDay ?? 0) || 0,
        pricePerExtraUser: Number(row.pricePerExtraUser ?? 0) || 0,
        tiers: Array.isArray(row.tiers)
          ? row.tiers.map((tier) => {
              const t = (tier ?? {}) as Record<string, unknown>;
              return {
                upToGb: Number(t.upToGb ?? 0) || 0,
                pricePerGb: Number(t.pricePerGb ?? 0) || 0,
              };
            })
          : undefined,
      };
    }),
  });
}

export function parseUsagePaygSubscriptions(raw: unknown): UsagePaygSubscription[] {
  if (!Array.isArray(raw)) return [];
  return raw.flatMap((row) => {
    const value = (row ?? {}) as Record<string, unknown>;
    const parsed = UsagePaygSubscriptionSchema.safeParse({
      ...value,
      id: Number(value.id ?? 0),
      tgUserId: Number(value.tgUserId ?? 0),
      email: String(value.email ?? ''),
      inboundIds: String(value.inboundIds ?? ''),
      groupName: value.groupName ? String(value.groupName) : undefined,
      panelServerId: value.panelServerId ? String(value.panelServerId) : undefined,
      rateKey: value.rateKey ? String(value.rateKey) : undefined,
      status: String(value.status ?? ''),
      provisionedAt: Number(value.provisionedAt ?? 0),
      lastBilledAt: Number(value.lastBilledAt ?? 0),
      lastTrafficBytes: Number(value.lastTrafficBytes ?? 0),
      lastExtraUsers: Number(value.lastExtraUsers ?? 0),
      suspendedAt: Number(value.suspendedAt ?? 0),
      createdAt: Number(value.createdAt ?? 0),
      updatedAt: Number(value.updatedAt ?? 0),
    });
    return parsed.success ? [parsed.data] : [];
  });
}

export function parseUsagePaygInvoices(raw: unknown): UsagePaygInvoice[] {
  if (!Array.isArray(raw)) return [];
  return raw.flatMap((row) => {
    const value = (row ?? {}) as Record<string, unknown>;
    const parsed = UsagePaygInvoiceSchema.safeParse({
      ...value,
      id: Number(value.id ?? 0),
      serviceId: Number(value.serviceId ?? 0),
      tgUserId: Number(value.tgUserId ?? 0),
      email: String(value.email ?? ''),
      periodStart: Number(value.periodStart ?? 0),
      periodEnd: Number(value.periodEnd ?? 0),
      trafficBytes: Number(value.trafficBytes ?? 0),
      extraUsers: Number(value.extraUsers ?? 0),
      days: Number(value.days ?? 0),
      amount: Number(value.amount ?? 0),
      charged: Number(value.charged ?? 0),
      balanceAfter: Number(value.balanceAfter ?? 0),
      suspended: Boolean(value.suspended),
      createdAt: Number(value.createdAt ?? 0),
    });
    return parsed.success ? [parsed.data] : [];
  });
}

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
  rejectReason: z.string().optional(),
  deliverNote: z.string().optional(),
  feedbackRating: z.string().optional(),
  createdAt: z.number().optional(),
});

export type ShopOrder = z.infer<typeof ShopOrderSchema>;

// One discount code in the panel's table. Plans and categories are JSON string
// lists, so a narrowed coupon carries the ids it covers and an empty list means
// the whole store.
export const ShopDiscountSchema = z.object({
  id: z.number(),
  code: z.string(),
  kind: z.string(),
  value: z.number(),
  maxUses: z.number(),
  used: z.number(),
  perUserMax: z.number(),
  minPrice: z.number(),
  firstOrder: z.boolean(),
  expiresAt: z.number(),
  plans: z.string(),
  categories: z.string(),
  enable: z.boolean(),
  createdAt: z.number().optional(),
});

export type ShopDiscount = z.infer<typeof ShopDiscountSchema>;

// Server data can miss a field; fill the gaps before the strict schema sees it.
export function parseShopSettings(raw: unknown): ShopSettings {
  const value = (raw ?? {}) as Partial<ShopSettings>;
  const blocked = Array.isArray(value.blockedBuyers) ? value.blockedBuyers : [];
  return ShopSettingsSchema.parse({
    enable: Boolean(value.enable),
    cardNumber: value.cardNumber ?? '',
    cardHolder: value.cardHolder ?? '',
    inboundIds: (value.inboundIds ?? []).map((id) => Number(id)),
    walletEnable: Boolean(value.walletEnable),
    minTopup: Number(value.minTopup ?? 0),
    cashbackPercent: Number(value.cashbackPercent ?? 0),
    walletAutoDeliver: Boolean(value.walletAutoDeliver),
    lowStockThreshold: Number(value.lowStockThreshold ?? 0),
    blockedBuyers: (blocked as unknown[]).map((id) => Number(id)).filter((id) => id > 0),
    trialEnable: Boolean(value.trialEnable),
    trialTrafficGb: Number(value.trialTrafficGb ?? 0),
    trialDays: Number(value.trialDays ?? 0),
    // A shop saved before renewal existed has no mode; the default is what the
    // service also assumes, so the form and the bot agree on an old row.
    renewEnable: Boolean(value.renewEnable),
    renewMode: value.renewMode === 'reset' ? 'reset' : 'add',
    // An old row carries no referral settings; the form shows the defaults the
    // service also assumes.
    referralEnable: Boolean(value.referralEnable),
    referralMode:
      value.referralMode === 'fixed'
        ? 'fixed'
        : value.referralMode === 'both'
          ? 'both'
          : 'percent',
    referralPercent: Number(value.referralPercent ?? 0),
    referralFixed: Number(value.referralFixed ?? 0),
    referralNewUserCredit: Number(value.referralNewUserCredit ?? 0),
    reminderEnable: Boolean(value.reminderEnable),
    reminderTrafficPercent: Number(value.reminderTrafficPercent ?? 0),
    reminderExpiryDays: Number(value.reminderExpiryDays ?? 0),
    loyaltyEnable: Boolean(value.loyaltyEnable),
    loyaltyOrders: Number(value.loyaltyOrders ?? 0),
    loyaltyPercent: Number(value.loyaltyPercent ?? 0),
    topupBonusPercent: Number(value.topupBonusPercent ?? 0),
    topupBonusMin: Number(value.topupBonusMin ?? 0),
    topupBonusMax: Number(value.topupBonusMax ?? 0),
    unpaidHours: Number(value.unpaidHours ?? 0),
    receiptNudgeMinutes: Number(value.receiptNudgeMinutes ?? 0),
    channelGateEnable: Boolean(value.channelGateEnable),
    channelGateId: String(value.channelGateId ?? ''),
    channelGateLink: String(value.channelGateLink ?? ''),
    saleEnable: Boolean(value.saleEnable),
    salePercent: Number(value.salePercent ?? 0),
    saleStartsAt: Number(value.saleStartsAt ?? 0),
    saleEndsAt: Number(value.saleEndsAt ?? 0),
    paymentNote: String(value.paymentNote ?? ''),
    supportLink: String(value.supportLink ?? ''),
    topupPresets: (Array.isArray(value.topupPresets) ? value.topupPresets : [])
      .map((amount) => Number(amount))
      .filter((amount) => Number.isInteger(amount) && amount > 0),
    rejectReasons: (Array.isArray(value.rejectReasons) ? value.rejectReasons : [])
      .map((reason) => String(reason).trim())
      .filter(Boolean),
    deliverNotes: (Array.isArray(value.deliverNotes) ? value.deliverNotes : [])
      .map((note) => String(note).trim())
      .filter(Boolean),
    feedbackEnable: Boolean(value.feedbackEnable),
    feedbackDelayHours: Number(value.feedbackDelayHours ?? 24),
    reportEnable: Boolean(value.reportEnable),
    reportHour: Number(value.reportHour ?? 0),
    // An old row carries no pay-as-you-go settings; the ranges fall back to the
    // defaults the service normalizes them to, so both sides agree.
    paygEnable: Boolean(value.paygEnable),
    paygBasePrice: Number(value.paygBasePrice ?? 0),
    paygPricePerGb: Number(value.paygPricePerGb ?? 0),
    paygPricePerDay: Number(value.paygPricePerDay ?? 0),
    paygRoundTo: Number(value.paygRoundTo ?? 0),
    paygMinGb: Number(value.paygMinGb || 1),
    paygMaxGb: Number(value.paygMaxGb || 100),
    paygGbStep: Number(value.paygGbStep || 1),
    paygMinDays: Number(value.paygMinDays || 1),
    paygMaxDays: Number(value.paygMaxDays || 30),
    paygDayStep: Number(value.paygDayStep || 1),
    paygPerBuyer: Number(value.paygPerBuyer ?? 0),
    paygPresets: (Array.isArray(value.paygPresets) ? value.paygPresets : [])
      .map((preset) => ({
        gb: Number((preset as Partial<ShopPaygPreset>)?.gb ?? 0),
        days: Number((preset as Partial<ShopPaygPreset>)?.days ?? 0),
      }))
      .filter(
        (preset) =>
          Number.isInteger(preset.gb) &&
          preset.gb > 0 &&
          Number.isInteger(preset.days) &&
          preset.days > 0,
      ),
    paygNote: String(value.paygNote ?? ''),
    brandName: String(value.brandName ?? ''),
    brandTagline: String(value.brandTagline ?? ''),
    termsEnable: Boolean(value.termsEnable),
    termsText: String(value.termsText ?? ''),
    addExistingEnable: Boolean(value.addExistingEnable),
    addExistingUsernameEnable: Boolean(value.addExistingUsernameEnable),
    adEnable: Boolean(value.adEnable),
    adText: String(value.adText ?? ''),
    adButtonText: String(value.adButtonText ?? ''),
    adButtonUrl: String(value.adButtonUrl ?? ''),
    expiredCleanupEnable: Boolean(value.expiredCleanupEnable),
    expiredCleanupDays: Math.max(
      0,
      Math.min(3650, Math.trunc(Number(value.expiredCleanupDays ?? 0) || 0)),
    ),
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
        stock: Number(value.stock ?? 0),
        perBuyer: Number(value.perBuyer ?? 0),
        sellFrom: Number(value.sellFrom ?? 0),
        sellUntil: Number(value.sellUntil ?? 0),
        note: String(value.note ?? ''),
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

export function parseShopDiscounts(raw: unknown): ShopDiscount[] {
  if (!Array.isArray(raw)) return [];
  return raw.flatMap((row) => {
    const value = (row ?? {}) as Record<string, unknown>;
    const id = Number(value.id ?? 0);
    if (!id) return [];
    const parsed = ShopDiscountSchema.safeParse({
      id,
      code: String(value.code ?? ''),
      kind: String(value.kind ?? 'percent'),
      value: Number(value.value ?? 0),
      maxUses: Number(value.maxUses ?? 0),
      used: Number(value.used ?? 0),
      perUserMax: Number(value.perUserMax ?? 1),
      minPrice: Number(value.minPrice ?? 0),
      firstOrder: Boolean(value.firstOrder),
      expiresAt: Number(value.expiresAt ?? 0),
      plans: String(value.plans ?? '[]'),
      categories: String(value.categories ?? '[]'),
      enable: Boolean(value.enable),
      createdAt:
        value.createdAt === undefined || value.createdAt === null
          ? undefined
          : Number(value.createdAt),
    });
    return parsed.success ? [parsed.data] : [];
  });
}
