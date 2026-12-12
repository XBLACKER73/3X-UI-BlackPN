import { z } from 'zod';

const trafficGb = z.number().int().min(1).max(10000);
const days = z.number().int().min(1).max(365);
const price = z.number().int().min(0);

export const ShopPlanSchema = z.object({
  id: z.string().optional(),
  category: z.string().optional(),
  trafficGb: trafficGb,
  days: days,
  price: price,
});

export type ShopPlan = z.infer<typeof ShopPlanSchema>;

export const ShopConfigSchema = z.object({
  enable: z.boolean(),
  cardNumber: z.string().optional(),
  cardHolder: z.string().optional(),
  inboundIds: z.array(z.number()).optional(),
  plans: z.array(ShopPlanSchema).default([]),
});

export type ShopConfigInput = z.infer<typeof ShopConfigSchema>;

export const ShopConfigResponseSchema = ShopConfigSchema.extend({
  inboundIds: z.array(z.number()).default([]),
  plans: z.array(ShopPlanSchema).default([]),
});

export const ShopOrderSchema = z.object({
  id: z.number().int(),
  tgUserId: z.number().int(),
  planId: z.string(),
  planTitle: z.string(),
  trafficGb: z.number().int(),
  days: z.number().int(),
  price: z.number().int(),
  inboundId: z.number().int(),
  inboundIds: z.string(),
  status: z.enum(['pending', 'approved', 'rejected']),
  email: z.string(),
  createdAt: z.number().int(),
  updatedAt: z.number().int(),
});

export type ShopOrder = z.infer<typeof ShopOrderSchema>;
