import { useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  Alert,
  AutoComplete,
  Button,
  Card,
  Col,
  ConfigProvider,
  Divider,
  Form,
  Input,
  InputNumber,
  Layout,
  Modal,
  Result,
  Row,
  Segmented,
  Select,
  Space,
  Spin,
  Statistic,
  Switch,
  Table,
  Tabs,
  Tag,
  Tooltip,
  Typography,
  message,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import {
  ArrowDownOutlined,
  ArrowUpOutlined,
  CheckCircleOutlined,
  ClockCircleOutlined,
  DeleteOutlined,
  EditOutlined,
  GiftOutlined,
  PlusOutlined,
  ReloadOutlined,
  SaveOutlined,
  SettingOutlined,
  ShopOutlined,
  ShoppingCartOutlined,
  TagsOutlined,
  ThunderboltOutlined,
  UnorderedListOutlined,
  WalletOutlined,
} from '@ant-design/icons';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import dayjs from 'dayjs';
import type { Dayjs } from 'dayjs';
import { useSearchParams } from 'react-router';

import { HttpUtil } from '@/utils';
import { setMessageInstance } from '@/utils/messageBus';
import { useTheme } from '@/hooks/useTheme';
import { useMediaQuery } from '@/hooks/useMediaQuery';
import { usePageTitle } from '@/hooks/usePageTitle';
import { useInboundOptions } from '@/api/queries/useInboundOptions';
import { selectTagRender } from '@/components/form/SelectTag';
import DateTimePicker from '@/components/form/DateTimePicker';
import {
  parseShopOrders,
  parseShopPlans,
  parseShopSettings,
  parseShopStats,
  type ShopOrder,
  type ShopPaygPreset,
  type ShopPlan,
  type ShopSettings,
} from '@/schemas/shop';
import AppSidebar from '@/layouts/AppSidebar';
import ShopDiscounts from './ShopDiscounts';
import ShopTopups from './ShopTopups';
import ShopUsagePayg from './ShopUsagePayg';
import './ShopPage.css';

// The section switch is URL-addressable, so the page's tests can open a tab and
// the settings fallback is the same object the API replaces.
export const emptySettings: ShopSettings = {
  enable: false,
  cardNumber: '',
  cardHolder: '',
  inboundIds: [],
  walletEnable: false,
  minTopup: 0,
  cashbackPercent: 0,
  walletAutoDeliver: false,
  lowStockThreshold: 0,
  blockedBuyers: [],
  trialEnable: false,
  trialTrafficGb: 0,
  trialDays: 0,
  renewEnable: false,
  renewMode: 'add',
  referralEnable: false,
  referralMode: 'percent',
  referralPercent: 10,
  referralFixed: 0,
  referralNewUserCredit: 0,
  reminderEnable: false,
  reminderTrafficPercent: 0,
  reminderExpiryDays: 0,
  loyaltyEnable: false,
  loyaltyOrders: 3,
  loyaltyPercent: 10,
  topupBonusPercent: 0,
  topupBonusMin: 0,
  topupBonusMax: 0,
  unpaidHours: 0,
  receiptNudgeMinutes: 0,
  channelGateEnable: false,
  channelGateId: '',
  channelGateLink: '',
  saleEnable: false,
  salePercent: 20,
  saleStartsAt: 0,
  saleEndsAt: 0,
  paymentNote: '',
  supportLink: '',
  topupPresets: [],
  rejectReasons: [],
  deliverNotes: [],
  feedbackEnable: false,
  feedbackDelayHours: 24,
  reportEnable: false,
  reportHour: 9,
  paygEnable: false,
  paygBasePrice: 0,
  paygPricePerGb: 0,
  paygPricePerDay: 0,
  paygRoundTo: 0,
  paygMinGb: 1,
  paygMaxGb: 100,
  paygGbStep: 1,
  paygMinDays: 1,
  paygMaxDays: 30,
  paygDayStep: 1,
  paygPerBuyer: 0,
  paygPresets: [],
  paygNote: '',
  brandName: '',
  brandTagline: '',
  termsEnable: false,
  termsText: '',
  addExistingEnable: false,
  addExistingUsernameEnable: false,
  adEnable: false,
  adText: '',
  adButtonText: '',
  adButtonUrl: '',
  expiredCleanupEnable: false,
  expiredCleanupDays: 0,
};

const planDefaults = {
  category: '',
  trafficGb: 30,
  days: 30,
  price: 100000,
  stock: 0,
  perBuyer: 0,
  sellFrom: 0,
  sellUntil: 0,
  note: '',
  enabled: true,
};

// Form.Item clones its child with value/onChange, while DateTimePicker asks for
// them explicitly, so this thin bridge keeps the modal on Form.Item's
// getValueProps/normalize pair for the epoch millis the plan API expects.
function PlanDateTimePicker({
  value,
  onChange,
  id,
}: {
  value?: Dayjs | null;
  onChange?: (next: Dayjs | null) => void;
  id?: string;
}) {
  return <DateTimePicker id={id} value={value ?? null} onChange={onChange ?? (() => undefined)} />;
}

const shopKeys = {
  settings: ['shop', 'settings'] as const,
  plans: ['shop', 'plans'] as const,
  orders: ['shop', 'orders'] as const,
  stats: ['shop', 'stats'] as const,
};

// The page is split into tabs and the open one lives in the URL (?tab=orders),
// so a reload keeps the section and a link can point at it. Orders come first:
// a waiting order is the reason an admin opens this page at all.
const shopTabs = ['orders', 'plans', 'coupons', 'wallet', 'settings', 'payg'] as const;
type ShopTab = (typeof shopTabs)[number];
const defaultShopTab: ShopTab = 'orders';

async function fetchSettings(): Promise<ShopSettings> {
  const msg = await HttpUtil.get('/panel/api/shop/config', undefined, { silent: true });
  if (!msg.success) throw new Error(msg.msg || 'Failed to load the shop settings');
  return parseShopSettings(msg.obj);
}

async function fetchPlans(): Promise<ShopPlan[]> {
  const msg = await HttpUtil.get('/panel/api/shop/plans', undefined, { silent: true });
  if (!msg.success) throw new Error(msg.msg || 'Failed to load the shop plans');
  return parseShopPlans(msg.obj);
}

async function fetchOrders(): Promise<ShopOrder[]> {
  const msg = await HttpUtil.get('/panel/api/shop/orders', undefined, { silent: true });
  if (!msg.success) throw new Error(msg.msg || 'Failed to load the shop orders');
  return parseShopOrders(msg.obj);
}

async function fetchStats() {
  const msg = await HttpUtil.get('/panel/api/shop/stats', undefined, { silent: true });
  if (!msg.success) throw new Error(msg.msg || 'Failed to load the shop summary');
  return parseShopStats(msg.obj);
}

function planLabel(plan: ShopPlan): string {
  return `${plan.trafficGb} GB / ${plan.days}d`;
}

function formatPrice(value: number): string {
  return new Intl.NumberFormat().format(value || 0);
}

// A quick pay-as-you-go package is typed as "GB:days", "GBxDays" or "GB/Days",
// the same separators the bot's admin screen accepts.
function parsePaygPresetToken(raw: string): ShopPaygPreset | null {
  const match = raw.trim().match(/^(\d+)\s*[:x×/-]\s*(\d+)$/i);
  if (!match) return null;
  const gb = Number(match[1]);
  const days = Number(match[2]);
  if (!Number.isInteger(gb) || !Number.isInteger(days) || gb <= 0 || days <= 0) return null;
  return { gb, days };
}

const statusMeta: Record<string, { key: string; color: string }> = {
  awaiting_receipt: { key: 'pages.shop.statusAwaitingReceipt', color: 'blue' },
  pending: { key: 'pages.shop.statusPending', color: 'gold' },
  approved: { key: 'pages.shop.statusApproved', color: 'green' },
  rejected: { key: 'pages.shop.statusRejected', color: 'red' },
  canceled: { key: 'pages.shop.statusCanceled', color: 'default' },
};

function statusTag(status: string) {
  return statusMeta[status] ?? { key: '', color: 'default' };
}

export default function ShopPage() {
  usePageTitle();
  const { t } = useTranslation();
  const { isDark, isUltra, antdThemeConfig } = useTheme();
  const { isMobile } = useMediaQuery();
  const [messageApi, messageContextHolder] = message.useMessage();
  const [modal, modalContextHolder] = Modal.useModal();
  const [planForm] = Form.useForm<typeof planDefaults>();
  const queryClient = useQueryClient();

  useEffect(() => {
    setMessageInstance(messageApi);
  }, [messageApi]);

  const settingsQuery = useQuery({ queryKey: shopKeys.settings, queryFn: fetchSettings });
  const plansQuery = useQuery({ queryKey: shopKeys.plans, queryFn: fetchPlans });
  const ordersQuery = useQuery({ queryKey: shopKeys.orders, queryFn: fetchOrders });
  const statsQuery = useQuery({ queryKey: shopKeys.stats, queryFn: fetchStats });
  const { data: inbounds = [] } = useInboundOptions();

  const savedSettings = settingsQuery.data ?? emptySettings;
  const [draft, setDraft] = useState<ShopSettings | null>(null);
  const settings = draft ?? savedSettings;
  const plans = useMemo(() => plansQuery.data ?? [], [plansQuery.data]);
  const orders = useMemo(() => ordersQuery.data ?? [], [ordersQuery.data]);
  const activePlans = plans.filter((plan) => !plan.disabled).length;
  const pendingOrders = orders.filter((order) => order.status === 'pending').length;

  const [savingSettings, setSavingSettings] = useState(false);
  const [settingsTouched, setSettingsTouched] = useState(false);
  const [planModalOpen, setPlanModalOpen] = useState(false);
  const [planTarget, setPlanTarget] = useState<ShopPlan | null>(null);
  const [planSaving, setPlanSaving] = useState(false);
  const [busyPlanId, setBusyPlanId] = useState<string | null>(null);
  const [busyOrderId, setBusyOrderId] = useState<number | null>(null);
  const [statusFilter, setStatusFilter] = useState<
    'all' | 'awaiting_receipt' | 'pending' | 'approved' | 'rejected' | 'canceled'
  >('all');

  // The wallet tab only exists while the wallet does, so a saved link cannot
  // open a section the shop has switched off.
  const [searchParams, setSearchParams] = useSearchParams();
  const availableTabs = useMemo(
    () => shopTabs.filter((key) => key !== 'wallet' || settings.walletEnable),
    [settings.walletEnable],
  );
  const requestedTab = searchParams.get('tab');
  const tab: ShopTab =
    requestedTab && availableTabs.includes(requestedTab as ShopTab)
      ? (requestedTab as ShopTab)
      : defaultShopTab;
  const switchTab = useCallback(
    (key: string) => {
      const next = new URLSearchParams(searchParams);
      next.set('tab', key);
      setSearchParams(next, { replace: true });
    },
    [searchParams, setSearchParams],
  );

  const settingErrors = useMemo(() => {
    const errors: Record<string, string> = {};
    // An enabled trial needs a size; the pair is optional while it is off.
    if (settings.trialEnable && (settings.trialTrafficGb < 1 || settings.trialDays < 1)) {
      errors.trial = t('pages.shop.errTrial');
    }
    // A reward needs a wallet to hold it and an amount to pay.
    if (settings.referralEnable) {
      if (!settings.walletEnable) {
        errors.referral = t('pages.shop.errReferralWallet');
      } else if (
        ((settings.referralMode === 'percent' || settings.referralMode === 'both') &&
          settings.referralPercent < 1) ||
        ((settings.referralMode === 'fixed' || settings.referralMode === 'both') &&
          settings.referralFixed < 1)
      ) {
        errors.referral = t('pages.shop.errReferralReward');
      }
    }
    // A reminder with neither threshold would never fire.
    if (
      settings.reminderEnable &&
      settings.reminderTrafficPercent === 0 &&
      settings.reminderExpiryDays === 0
    ) {
      errors.reminder = t('pages.shop.errReminder');
    }
    if (settings.loyaltyEnable) {
      if (settings.loyaltyOrders < 1) errors.loyalty = t('pages.shop.errLoyaltyOrders');
      else if (settings.loyaltyPercent < 1) errors.loyalty = t('pages.shop.errLoyaltyPercent');
    }
    // A bonus is extra balance, so it lives in the wallet section; the amounts
    // and the share are checked together.
    if (settings.walletEnable && settings.topupBonusPercent > 0) {
      if (settings.topupBonusMin < 0 || settings.topupBonusMax < 0) {
        errors.topupBonus = t('pages.shop.errTopupBonusAmount');
      } else if (settings.topupBonusPercent > 100) {
        errors.topupBonus = t('pages.shop.errTopupBonusPercent');
      }
    }
    if (settings.unpaidHours < 0 || settings.unpaidHours > 720) {
      errors.unpaidHours = t('pages.shop.errUnpaidHours');
    }
    if (settings.receiptNudgeMinutes < 0 || settings.receiptNudgeMinutes > 1440) {
      errors.receiptNudge = t('pages.shop.errReceiptNudge');
    }
    // A switched-on gate needs somewhere to send the buyer; the panel refuses it
    // before the service has to.
    if (settings.channelGateEnable && !settings.channelGateId.trim()) {
      errors.channelGate = t('pages.shop.errChannelGate');
    } else if (settings.channelGateLink.length > 256) {
      errors.channelGate = t('pages.shop.errChannelGate');
    }
    // A sale is a rate plus an optional window; both sides of the window may be
    // empty, but an end before the start would silently never trigger.
    if (settings.salePercent < 0 || settings.salePercent > 90) {
      errors.sale = t('pages.shop.errSalePercent');
    } else if (
      settings.saleStartsAt > 0 &&
      settings.saleEndsAt > 0 &&
      settings.saleEndsAt <= settings.saleStartsAt
    ) {
      errors.sale = t('pages.shop.errSaleWindow');
    } else if (settings.saleEnable && settings.salePercent <= 0) {
      errors.sale = t('pages.shop.errSalePercent');
    }
    if (settings.reportHour < 0 || settings.reportHour > 23) {
      errors.report = t('pages.shop.errReportHour');
    }
    // The note and the help button are optional, but a note past a paragraph or
    // a link Telegram would refuse must not reach the bot.
    if (settings.paymentNote.length > 300) {
      errors.paymentNote = t('pages.shop.errPaymentNote');
    }
    if (settings.brandName.trim().length > 64) {
      errors.brandName = t('pages.shop.errBrandName');
    }
    if (settings.brandTagline.trim().length > 200) {
      errors.brandTagline = t('pages.shop.errBrandTagline');
    }
    if (settings.termsText.trim().length > 4000) {
      errors.termsText = t('pages.shop.errTermsText');
    } else if (settings.termsEnable && !settings.termsText.trim()) {
      errors.termsText = t('pages.shop.errTermsText');
    }
    if (settings.adText.trim().length > 500) {
      errors.adText = t('pages.shop.errAdText');
    }
    if (settings.adButtonText.trim().length > 64) {
      errors.adButtonText = t('pages.shop.errAdButtonText');
    }
    if (settings.adButtonUrl.trim().length > 0) {
      if (
        settings.adButtonUrl.trim().length > 300 ||
        !/^(https?:\/\/|tg:\/\/)/i.test(settings.adButtonUrl.trim())
      ) {
        errors.adButtonUrl = t('pages.shop.errAdButtonUrl');
      }
    }
    if (
      !Number.isInteger(settings.expiredCleanupDays) ||
      settings.expiredCleanupDays < 0 ||
      settings.expiredCleanupDays > 3650
    ) {
      errors.expiredCleanup = t('pages.shop.errExpiredCleanup');
    }
    if (settings.supportLink.length > 0) {
      if (settings.supportLink.length > 256) {
        errors.supportLink = t('pages.shop.errSupportLink');
      } else if (!/^(https?:\/\/|tg:\/\/)/i.test(settings.supportLink)) {
        errors.supportLink = t('pages.shop.errSupportLink');
      }
    }
    if (
      settings.topupPresets.length > 5 ||
      settings.topupPresets.some(
        (amount) => amount < Math.max(1, settings.minTopup) || amount > 10_000_000_000,
      )
    ) {
      errors.topupPresets = t('pages.shop.errTopupPresets');
    }
    if (
      settings.rejectReasons.length > 6 ||
      settings.rejectReasons.some((reason) => reason.trim().length === 0 || reason.length > 60)
    ) {
      errors.rejectReasons = t('pages.shop.errRejectReasons');
    }
    if (
      settings.deliverNotes.length > 6 ||
      settings.deliverNotes.some((note) => note.trim().length === 0 || note.length > 60)
    ) {
      errors.deliverNotes = t('pages.shop.errDeliverNotes');
    }
    // The question needs a real wait, so it never goes out on delivery itself.
    if (
      (settings.feedbackEnable || settings.feedbackDelayHours !== 0) &&
      (settings.feedbackDelayHours < 1 || settings.feedbackDelayHours > 720)
    ) {
      errors.feedback = t('pages.shop.errFeedbackDelay');
    }
    // Pay as you go: amounts share one bound, ranges and steps must leave a real
    // choice, presets sit inside the range without repeats, and enabling needs a price.
    if (
      [
        settings.paygBasePrice,
        settings.paygPricePerGb,
        settings.paygPricePerDay,
        settings.paygRoundTo,
      ].some((amount) => !Number.isFinite(amount) || amount < 0 || amount > 1_000_000_000)
    ) {
      errors.paygAmounts = t('pages.shop.errPaygAmounts');
    } else if (settings.paygPerBuyer < 0 || settings.paygPerBuyer > 1000) {
      errors.paygPerBuyer = t('pages.shop.errPaygPerBuyer');
    } else if (
      settings.paygMinGb < 1 ||
      settings.paygMaxGb > 10_000 ||
      settings.paygMaxGb < settings.paygMinGb ||
      settings.paygMinDays < 1 ||
      settings.paygMaxDays > 3650 ||
      settings.paygMaxDays < settings.paygMinDays
    ) {
      errors.paygRange = t('pages.shop.errPaygRange');
    } else if (
      settings.paygGbStep < 1 ||
      settings.paygGbStep > settings.paygMaxGb ||
      settings.paygDayStep < 1 ||
      settings.paygDayStep > settings.paygMaxDays
    ) {
      errors.paygStep = t('pages.shop.errPaygStep');
    } else if (settings.paygNote.trim().length > 300) {
      errors.paygNote = t('pages.shop.errPaygNote');
    } else if (
      settings.paygPresets.length > 6 ||
      settings.paygPresets.some(
        (preset) =>
          preset.gb < 1 ||
          preset.gb > 10_000 ||
          preset.days < 1 ||
          preset.days > 3650 ||
          (settings.paygEnable &&
            (preset.gb < settings.paygMinGb ||
              preset.gb > settings.paygMaxGb ||
              preset.days < settings.paygMinDays ||
              preset.days > settings.paygMaxDays)),
      ) ||
      new Set(settings.paygPresets.map((preset) => `${preset.gb}:${preset.days}`)).size !==
        settings.paygPresets.length
    ) {
      errors.paygPresets = t('pages.shop.errPaygPresets');
    } else if (
      settings.paygEnable &&
      settings.paygBasePrice <= 0 &&
      settings.paygPricePerGb <= 0 &&
      settings.paygPricePerDay <= 0
    ) {
      errors.paygPrice = t('pages.shop.errPaygPrice');
    }
    if (!settings.enable) return errors;
    if (!settings.cardNumber.trim()) errors.cardNumber = t('pages.shop.errCardNumber');
    if (!settings.cardHolder.trim()) errors.cardHolder = t('pages.shop.errCardHolder');
    if (settings.inboundIds.length === 0) errors.inboundIds = t('pages.shop.errInbound');
    // A shop opened only for pay-as-you-go does not need a fixed plan.
    const paygSells =
      settings.paygEnable &&
      (settings.paygBasePrice > 0 || settings.paygPricePerGb > 0 || settings.paygPricePerDay > 0);
    if (activePlans === 0 && !paygSells) errors.plans = t('pages.shop.errPlan');
    return errors;
  }, [activePlans, settings, t]);

  const patchSettings = useCallback(
    (changes: Partial<ShopSettings>) => {
      setSettingsTouched(true);
      setDraft((prev) => ({ ...(prev ?? savedSettings), ...changes }));
    },
    [savedSettings],
  );

  const saveSettings = useCallback(async () => {
    setSettingsTouched(true);
    if (Object.keys(settingErrors).length > 0) {
      messageApi.error(t('pages.shop.validation_error'));
      return;
    }
    setSavingSettings(true);
    try {
      const payload: ShopSettings = {
        ...settings,
        cardNumber: settings.cardNumber.trim(),
        cardHolder: settings.cardHolder.trim(),
      };
      const msg = await HttpUtil.post('/panel/api/shop/config', payload, {
        silent: true,
        headers: { 'Content-Type': 'application/json' },
      });
      if (!msg.success) {
        messageApi.error(msg.msg || t('somethingWentWrong'));
        return;
      }
      messageApi.success(msg.msg || t('pages.shop.toasts.save'));
      setDraft(null);
      setSettingsTouched(false);
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: shopKeys.settings }),
        queryClient.invalidateQueries({ queryKey: shopKeys.stats }),
      ]);
    } catch (error) {
      messageApi.error(error instanceof Error ? error.message : t('somethingWentWrong'));
    } finally {
      setSavingSettings(false);
    }
  }, [messageApi, queryClient, settingErrors, settings, t]);

  useEffect(() => {
    if (!planModalOpen) return;
    planForm.setFieldsValue(
      planTarget
        ? {
            category: planTarget.category,
            trafficGb: planTarget.trafficGb,
            days: planTarget.days,
            price: planTarget.price,
            stock: planTarget.stock,
            perBuyer: planTarget.perBuyer,
            sellFrom: planTarget.sellFrom ?? 0,
            sellUntil: planTarget.sellUntil ?? 0,
            note: planTarget.note ?? '',
            enabled: !planTarget.disabled,
          }
        : planDefaults,
    );
  }, [planForm, planModalOpen, planTarget]);

  const openPlanModal = useCallback((plan?: ShopPlan) => {
    setPlanTarget(plan ?? null);
    setPlanModalOpen(true);
  }, []);

  const closePlanModal = useCallback(() => {
    setPlanModalOpen(false);
    setPlanTarget(null);
    planForm.resetFields();
  }, [planForm]);

  const savePlan = useCallback(async () => {
    let values: typeof planDefaults;
    try {
      values = await planForm.validateFields();
    } catch {
      messageApi.error(t('pages.shop.validation_error'));
      return;
    }
    const category = (values.category ?? '').trim();
    const duplicate = plans.some(
      (plan) =>
        plan.id !== planTarget?.id &&
        plan.category.trim().toLowerCase() === category.toLowerCase() &&
        plan.trafficGb === values.trafficGb &&
        plan.days === values.days,
    );
    if (duplicate) {
      messageApi.error(t('pages.shop.errPlanDuplicate'));
      return;
    }
    // A closed window that ends before it opens sells nothing; the service
    // refuses it too, but the panel should say so before the round trip.
    if (values.sellFrom > 0 && values.sellUntil > 0 && values.sellUntil <= values.sellFrom) {
      messageApi.error(t('pages.shop.errPlanWindow'));
      return;
    }
    setPlanSaving(true);
    try {
      const payload = {
        category,
        trafficGb: values.trafficGb,
        days: values.days,
        price: values.price,
        stock: values.stock,
        perBuyer: values.perBuyer,
        sellFrom: values.sellFrom,
        sellUntil: values.sellUntil,
        note: values.note.trim(),
        disabled: !values.enabled,
      };
      const url = planTarget
        ? `/panel/api/shop/plans/${encodeURIComponent(planTarget.id)}/update`
        : '/panel/api/shop/plans';
      const msg = await HttpUtil.post(url, payload, {
        silent: true,
        headers: { 'Content-Type': 'application/json' },
      });
      if (!msg.success) {
        messageApi.error(msg.msg || t('somethingWentWrong'));
        return;
      }
      messageApi.success(
        msg.msg || t(planTarget ? 'pages.shop.toasts.planSave' : 'pages.shop.toasts.planCreate'),
      );
      closePlanModal();
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: shopKeys.plans }),
        queryClient.invalidateQueries({ queryKey: shopKeys.stats }),
      ]);
    } catch (error) {
      messageApi.error(error instanceof Error ? error.message : t('somethingWentWrong'));
    } finally {
      setPlanSaving(false);
    }
  }, [closePlanModal, messageApi, planForm, planTarget, plans, queryClient, t]);

  const togglePlan = useCallback(
    async (plan: ShopPlan, enabled: boolean) => {
      setBusyPlanId(plan.id);
      try {
        const msg = await HttpUtil.post(
          `/panel/api/shop/plans/${encodeURIComponent(plan.id)}/update`,
          {
            category: plan.category,
            trafficGb: plan.trafficGb,
            days: plan.days,
            price: plan.price,
            stock: plan.stock,
            perBuyer: plan.perBuyer,
            sellFrom: plan.sellFrom ?? 0,
            sellUntil: plan.sellUntil ?? 0,
            note: plan.note ?? '',
            disabled: !enabled,
          },
          { silent: true, headers: { 'Content-Type': 'application/json' } },
        );
        if (!msg.success) {
          messageApi.error(msg.msg || t('somethingWentWrong'));
          return;
        }
        await Promise.all([
          queryClient.invalidateQueries({ queryKey: shopKeys.plans }),
          queryClient.invalidateQueries({ queryKey: shopKeys.stats }),
        ]);
      } catch (error) {
        messageApi.error(error instanceof Error ? error.message : t('somethingWentWrong'));
      } finally {
        setBusyPlanId(null);
      }
    },
    [messageApi, queryClient, t],
  );

  const movePlan = useCallback(
    async (plan: ShopPlan, direction: 'up' | 'down') => {
      setBusyPlanId(plan.id);
      try {
        const msg = await HttpUtil.post(
          `/panel/api/shop/plans/${encodeURIComponent(plan.id)}/move`,
          { direction },
          { silent: true, headers: { 'Content-Type': 'application/json' } },
        );
        if (!msg.success) {
          messageApi.error(msg.msg || t('somethingWentWrong'));
          return;
        }
        await queryClient.invalidateQueries({ queryKey: shopKeys.plans });
      } catch (error) {
        messageApi.error(error instanceof Error ? error.message : t('somethingWentWrong'));
      } finally {
        setBusyPlanId(null);
      }
    },
    [messageApi, queryClient, t],
  );

  const confirmDeletePlan = useCallback(
    (plan: ShopPlan) => {
      modal.confirm({
        title: t('pages.shop.planDeleteConfirmTitle', { title: planLabel(plan) }),
        content: t('pages.shop.planDeleteConfirmContent'),
        okText: t('delete'),
        okType: 'danger',
        cancelText: t('cancel'),
        onOk: async () => {
          setBusyPlanId(plan.id);
          try {
            const msg = await HttpUtil.post(
              `/panel/api/shop/plans/${encodeURIComponent(plan.id)}/delete`,
              undefined,
              { silent: true },
            );
            if (!msg.success) {
              messageApi.error(msg.msg || t('somethingWentWrong'));
              return;
            }
            messageApi.success(msg.msg || t('pages.shop.toasts.planDelete'));
            await Promise.all([
              queryClient.invalidateQueries({ queryKey: shopKeys.plans }),
              queryClient.invalidateQueries({ queryKey: shopKeys.stats }),
            ]);
          } catch (error) {
            messageApi.error(error instanceof Error ? error.message : t('somethingWentWrong'));
          } finally {
            setBusyPlanId(null);
          }
        },
      });
    },
    [messageApi, modal, queryClient, t],
  );

  const actOnOrder = useCallback(
    async (order: ShopOrder, action: 'approve' | 'reject', reason = '') => {
      setBusyOrderId(order.id);
      try {
        const note = reason.trim();
        const payload = note === '' ? undefined : action === 'reject' ? { reason: note } : { note };
        const msg = await HttpUtil.post(`/panel/api/shop/orders/${order.id}/${action}`, payload, {
          silent: true,
        });
        if (!msg.success) {
          messageApi.error(msg.msg || t('somethingWentWrong'));
          return;
        }
        messageApi.success(msg.msg || t(`pages.shop.toasts.${action}`));
        await Promise.all([
          queryClient.invalidateQueries({ queryKey: shopKeys.orders }),
          queryClient.invalidateQueries({ queryKey: shopKeys.stats }),
        ]);
      } catch (error) {
        messageApi.error(error instanceof Error ? error.message : t('somethingWentWrong'));
      } finally {
        setBusyOrderId(null);
      }
    },
    [messageApi, queryClient, t],
  );

  const confirmOrderAction = useCallback(
    (order: ShopOrder, action: 'approve' | 'reject') => {
      const planLabel = order.planTitle || `${order.trafficGb ?? 0} GB / ${order.days ?? 0}d`;
      if (action === 'approve') {
        // The delivery note is a plain closure like the refusal reason: the
        // modal reads it when the admin confirms.
        let note = '';
        modal.confirm({
          title: t('pages.shop.approveConfirmTitle', { order: order.id }),
          content: (
            <Space direction="vertical" size={8} style={{ width: '100%' }}>
              <Typography.Text type="secondary">
                {t('pages.shop.approveConfirmContent', { title: planLabel })}
              </Typography.Text>
              <AutoComplete
                style={{ width: '100%' }}
                allowClear
                aria-label={t('pages.shop.deliverNoteLabel')}
                options={settings.deliverNotes.map((saved) => ({ value: saved }))}
                placeholder={t('pages.shop.deliverNoteHint')}
                onChange={(value) => {
                  note = value;
                }}
              />
            </Space>
          ),
          okText: t('pages.shop.approve'),
          cancelText: t('cancel'),
          onOk: () => actOnOrder(order, 'approve', note),
        });
        return;
      }
      // The reason is a plain closure: the modal reads it when the admin
      // confirms, whether they picked a saved note or typed their own.
      let reason = '';
      modal.confirm({
        title: t('pages.shop.rejectConfirmTitle', { order: order.id }),
        content: (
          <Space direction="vertical" size={8} style={{ width: '100%' }}>
            <Typography.Text type="secondary">
              {t('pages.shop.rejectConfirmContent', { title: planLabel })}
            </Typography.Text>
            <AutoComplete
              style={{ width: '100%' }}
              allowClear
              aria-label={t('pages.shop.rejectReasonLabel')}
              options={settings.rejectReasons.map((note) => ({ value: note }))}
              placeholder={t('pages.shop.rejectReasonHint')}
              onChange={(value) => {
                reason = value;
              }}
            />
          </Space>
        ),
        okText: t('pages.shop.reject'),
        okType: 'danger',
        cancelText: t('cancel'),
        onOk: () => actOnOrder(order, 'reject', reason),
      });
    },
    [actOnOrder, modal, settings.deliverNotes, settings.rejectReasons, t],
  );

  const inboundOptions = useMemo(
    () =>
      inbounds.map((inbound) => ({
        value: inbound.id,
        label: `${inbound.remark || `#${inbound.id}`} Â· ${inbound.protocol ?? ''}:${inbound.port ?? ''}`,
      })),
    [inbounds],
  );

  const categoryOptions = useMemo(
    () =>
      Array.from(new Set(plans.map((plan) => plan.category.trim()).filter(Boolean))).map(
        (category) => ({ value: category }),
      ),
    [plans],
  );

  const planColumns = useMemo<ColumnsType<ShopPlan>>(
    () => [
      {
        title: t('pages.shop.planCategory'),
        dataIndex: 'category',
        width: 170,
        render: (value: string, record) => (
          <Space size={4} wrap>
            {value ? (
              <Tag color="geekblue" style={{ margin: 0 }}>
                {value}
              </Tag>
            ) : (
              <Typography.Text type="secondary">-</Typography.Text>
            )}
            {record.note ? (
              <Tooltip title={record.note}>
                <Typography.Text type="secondary" aria-label={t('pages.shop.planNote')}>
                  📝
                </Typography.Text>
              </Tooltip>
            ) : null}
          </Space>
        ),
      },
      {
        title: t('pages.shop.planTraffic'),
        dataIndex: 'trafficGb',
        width: 130,
        render: (value: number) => `${value} GB`,
      },
      {
        title: t('pages.shop.planDays'),
        dataIndex: 'days',
        width: 110,
        render: (value: number) => `${value}`,
      },
      {
        title: t('pages.shop.planPrice'),
        dataIndex: 'price',
        width: 150,
        align: 'end',
        render: (value: number) => (
          <span className="shop-plan-price">
            {formatPrice(value)} {t('pages.shop.currency')}
          </span>
        ),
      },
      {
        title: t('pages.shop.planStock'),
        dataIndex: 'stock',
        width: 120,
        render: (value: number) =>
          value > 0 ? (
            `${value}`
          ) : (
            <Typography.Text type="secondary">{t('pages.shop.discountUnlimited')}</Typography.Text>
          ),
      },
      {
        title: t('pages.shop.planPerBuyer'),
        dataIndex: 'perBuyer',
        width: 120,
        render: (value: number) =>
          value > 0 ? (
            `${value}`
          ) : (
            <Typography.Text type="secondary">{t('pages.shop.discountUnlimited')}</Typography.Text>
          ),
      },
      {
        title: t('pages.shop.planStatus'),
        dataIndex: 'disabled',
        width: 190,
        render: (_value, record) => {
          // The window is scheduling, not a pause: the owner still sees the
          // plan switched on while the tag says when it opens or that it closed.
          const now = Date.now();
          const startsAt = record.sellFrom ?? 0;
          const endsAt = record.sellUntil ?? 0;
          const scheduled = !record.disabled && startsAt > now;
          const ended = !record.disabled && endsAt > 0 && endsAt <= now;
          return (
            <Space size={8} wrap>
              <Switch
                size="small"
                checked={!record.disabled}
                loading={busyPlanId === record.id}
                aria-label={t('pages.shop.planStatus')}
                onChange={(checked) => void togglePlan(record, checked)}
              />
              <Tag color={record.disabled ? 'red' : 'green'} style={{ margin: 0 }}>
                {t(record.disabled ? 'pages.shop.planDisabled' : 'pages.shop.planEnabled')}
              </Tag>
              {scheduled ? (
                <Tooltip title={new Date(startsAt).toLocaleString()}>
                  <Tag color="gold" style={{ margin: 0 }}>
                    {t('pages.shop.planScheduled')}
                  </Tag>
                </Tooltip>
              ) : null}
              {ended ? (
                <Tooltip title={new Date(endsAt).toLocaleString()}>
                  <Tag style={{ margin: 0 }}>{t('pages.shop.planEnded')}</Tag>
                </Tooltip>
              ) : null}
            </Space>
          );
        },
      },
      {
        title: t('pages.shop.orderActions'),
        width: 170,
        render: (_value, record, index) => (
          <Space size={4}>
            <Tooltip title={t('pages.shop.planMoveUp')}>
              <Button
                type="text"
                size="small"
                disabled={index === 0 || busyPlanId === record.id}
                aria-label={`${t('pages.shop.planMoveUp')}: ${planLabel(record)}`}
                icon={<ArrowUpOutlined aria-hidden />}
                onClick={() => void movePlan(record, 'up')}
              />
            </Tooltip>
            <Tooltip title={t('pages.shop.planMoveDown')}>
              <Button
                type="text"
                size="small"
                disabled={index === plans.length - 1 || busyPlanId === record.id}
                aria-label={`${t('pages.shop.planMoveDown')}: ${planLabel(record)}`}
                icon={<ArrowDownOutlined aria-hidden />}
                onClick={() => void movePlan(record, 'down')}
              />
            </Tooltip>
            <Tooltip title={t('pages.shop.editPlan')}>
              <Button
                type="text"
                size="small"
                aria-label={`${t('pages.shop.editPlan')}: ${planLabel(record)}`}
                icon={<EditOutlined aria-hidden />}
                onClick={() => openPlanModal(record)}
              />
            </Tooltip>
            <Tooltip title={t('pages.shop.removePlan')}>
              <Button
                type="text"
                danger
                size="small"
                aria-label={`${t('pages.shop.removePlan')}: ${planLabel(record)}`}
                icon={<DeleteOutlined aria-hidden />}
                onClick={() => confirmDeletePlan(record)}
              />
            </Tooltip>
          </Space>
        ),
      },
    ],
    [busyPlanId, confirmDeletePlan, movePlan, openPlanModal, plans.length, t, togglePlan],
  );

  const orderColumns = useMemo<ColumnsType<ShopOrder>>(
    () => [
      { title: t('pages.shop.orderId'), dataIndex: 'id', width: 80 },
      {
        title: t('pages.shop.orderUser'),
        dataIndex: 'tgUserId',
        width: 150,
        render: (value: number) => (value ? <code>{value}</code> : '-'),
      },
      {
        title: t('pages.shop.orderPlan'),
        dataIndex: 'planTitle',
        width: 170,
        render: (value: string | undefined) => value || '-',
      },
      {
        title: t('pages.shop.orderPrice'),
        dataIndex: 'price',
        width: 140,
        align: 'end',
        render: (value: number) => `${formatPrice(value)} ${t('pages.shop.currency')}`,
      },
      {
        title: t('pages.shop.orderEmail'),
        dataIndex: 'email',
        width: 190,
        render: (value: string | undefined) =>
          value ? (
            <Typography.Text copyable={{ text: value }} ellipsis style={{ maxWidth: 170 }}>
              {value}
            </Typography.Text>
          ) : (
            '-'
          ),
      },
      {
        title: t('pages.shop.orderDate'),
        dataIndex: 'createdAt',
        width: 170,
        render: (value: number | undefined) => (value ? new Date(value).toLocaleString() : '-'),
      },
      {
        title: t('pages.shop.orderStatus'),
        dataIndex: 'status',
        width: 130,
        render: (value: string, record) => {
          const meta = statusTag(value);
          const tag = meta.key ? <Tag color={meta.color}>{t(meta.key)}</Tag> : <Tag>{value}</Tag>;
          // A refusal or a delivery carries its note, so the owner can see why
          // or what the buyer was told without opening the chat.
          const note =
            value === 'rejected'
              ? record.rejectReason
              : value === 'approved'
                ? record.deliverNote
                : undefined;
          if (note) {
            return (
              <Space size={4} wrap>
                {tag}
                <Tooltip title={note}>
                  <Typography.Text type="secondary" aria-label={t('pages.shop.orderNote')}>
                    ðŸ’¬
                  </Typography.Text>
                </Tooltip>
              </Space>
            );
          }
          return tag;
        },
      },
      {
        title: t('pages.shop.orderFeedback'),
        dataIndex: 'feedbackRating',
        width: 130,
        render: (value: string | undefined) => {
          if (value === 'up') return <Tag color="green">{t('pages.shop.feedbackGood')}</Tag>;
          if (value === 'down') return <Tag color="red">{t('pages.shop.feedbackBad')}</Tag>;
          return '-';
        },
      },
      {
        title: t('pages.shop.orderActions'),
        width: 200,
        render: (_value, record) =>
          record.status === 'pending' ? (
            <Space size="small" wrap>
              <Button
                type="primary"
                size="small"
                loading={busyOrderId === record.id}
                onClick={() => confirmOrderAction(record, 'approve')}
              >
                {t('pages.shop.approve')}
              </Button>
              <Button
                danger
                size="small"
                disabled={busyOrderId === record.id}
                onClick={() => confirmOrderAction(record, 'reject')}
              >
                {t('pages.shop.reject')}
              </Button>
            </Space>
          ) : null,
      },
    ],
    [busyOrderId, confirmOrderAction, t],
  );

  const filteredOrders = useMemo(
    () =>
      statusFilter === 'all' ? orders : orders.filter((order) => order.status === statusFilter),
    [orders, statusFilter],
  );

  const pageClass = useMemo(() => {
    const classes = ['shop-page'];
    if (isDark) classes.push('is-dark');
    if (isUltra) classes.push('is-ultra');
    return classes.join(' ');
  }, [isDark, isUltra]);

  const fetched = settingsQuery.isSuccess || settingsQuery.isError;
  const stats = statsQuery.data;
  const displayOrders = stats?.orders ?? orders.length;
  const displayPending = stats?.pending ?? pendingOrders;
  const displayRevenue =
    stats?.revenue ??
    orders.filter((o) => o.status === 'approved').reduce((sum, o) => sum + o.price, 0);
  const showSettingsError = (key: string) =>
    settingsTouched && settingErrors[key] ? settingErrors[key] : undefined;

  return (
    <ConfigProvider theme={antdThemeConfig}>
      {messageContextHolder}
      {modalContextHolder}
      <Layout className={pageClass}>
        <AppSidebar />
        <Layout className="content-shell">
          <Layout.Content id="content-layout" className="content-area">
            <Spin
              aria-live="off"
              spinning={!fetched}
              delay={200}
              description={t('loading')}
              size="large"
            >
              {!fetched ? (
                <div className="loading-spacer" />
              ) : settingsQuery.isError ? (
                <Result
                  status="error"
                  title={t('somethingWentWrong')}
                  subTitle={settingsQuery.error instanceof Error ? settingsQuery.error.message : ''}
                  extra={
                    <Button
                      type="primary"
                      loading={settingsQuery.isFetching}
                      onClick={() => void settingsQuery.refetch()}
                    >
                      {t('refresh')}
                    </Button>
                  }
                />
              ) : (
                <Row gutter={[isMobile ? 8 : 16, isMobile ? 8 : 12]}>
                  <Col span={24}>
                    <Card size="small" hoverable className="summary-card">
                      <Row gutter={[16, isMobile ? 16 : 12]}>
                        <Col xs={12} sm={12} md={6}>
                          <Statistic
                            title={t('pages.shop.enable')}
                            value={settings.enable ? t('enabled') : t('disabled')}
                            prefix={<ShopOutlined aria-hidden />}
                          />
                        </Col>
                        <Col xs={12} sm={12} md={6}>
                          <Statistic
                            title={t('pages.shop.activePlans')}
                            value={`${activePlans} / ${plans.length}`}
                            prefix={<TagsOutlined aria-hidden />}
                          />
                        </Col>
                        <Col xs={12} sm={12} md={6}>
                          <Statistic
                            title={t('pages.shop.statusPending')}
                            value={displayPending}
                            prefix={<ClockCircleOutlined aria-hidden />}
                          />
                        </Col>
                        <Col xs={12} sm={12} md={6}>
                          <Statistic
                            title={t('pages.shop.revenue')}
                            value={formatPrice(displayRevenue)}
                            suffix={t('pages.shop.currency')}
                            prefix={<WalletOutlined aria-hidden />}
                          />
                        </Col>
                      </Row>
                    </Card>
                  </Col>

                  <Col span={24}>
                    <Tabs
                      className="shop-tabs"
                      activeKey={tab}
                      onChange={switchTab}
                      items={[
                        {
                          key: 'orders',
                          label: (
                            <Space size={6}>
                              <ShoppingCartOutlined aria-hidden />
                              <span>{t('pages.shop.tabOrders')}</span>
                              {pendingOrders > 0 && (
                                <Tag color="gold" style={{ marginInlineEnd: 0 }}>
                                  {pendingOrders}
                                </Tag>
                              )}
                            </Space>
                          ),
                        },
                        {
                          key: 'plans',
                          label: (
                            <Space size={6}>
                              <TagsOutlined aria-hidden />
                              <span>{t('pages.shop.tabPlans')}</span>
                            </Space>
                          ),
                        },
                        {
                          key: 'coupons',
                          label: (
                            <Space size={6}>
                              <GiftOutlined aria-hidden />
                              <span>{t('pages.shop.tabCoupons')}</span>
                            </Space>
                          ),
                        },
                        ...(settings.walletEnable
                          ? [
                              {
                                key: 'wallet',
                                label: (
                                  <Space size={6}>
                                    <WalletOutlined aria-hidden />
                                    <span>{t('pages.shop.tabWallet')}</span>
                                  </Space>
                                ),
                              },
                            ]
                          : []),
                        {
                          key: 'settings',
                          label: (
                            <Space size={6}>
                              <SettingOutlined aria-hidden />
                              <span>{t('pages.shop.tabSettings')}</span>
                            </Space>
                          ),
                        },
                        {
                          key: 'payg',
                          label: (
                            <Space size={6}>
                              <ThunderboltOutlined aria-hidden />
                              <span>{t('pages.shop.tabUsagePayg')}</span>
                            </Space>
                          ),
                        },
                      ]}
                    />
                  </Col>

                  {tab === 'settings' && (
                    <Col span={24}>
                      <Card
                        size="small"
                        hoverable
                        title={t('pages.shop.settings')}
                        extra={
                          <div className="card-toolbar">
                            <Button
                              onClick={() => {
                                setDraft(null);
                                setSettingsTouched(false);
                              }}
                              disabled={savingSettings || draft === null}
                            >
                              {t('pages.shop.reset')}
                            </Button>
                            <Button
                              type="primary"
                              icon={<SaveOutlined aria-hidden />}
                              loading={savingSettings}
                              onClick={() => void saveSettings()}
                            >
                              {t('pages.shop.save')}
                            </Button>
                          </div>
                        }
                      >
                        <Alert type="info" showIcon title={t('pages.shop.desc')} />
                        <Form
                          layout="vertical"
                          className="shop-form"
                          onFinish={() => void saveSettings()}
                        >
                          <Row gutter={[16, 0]}>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item label={t('pages.shop.enable')} htmlFor="shop-enable">
                                <Switch
                                  id="shop-enable"
                                  checked={settings.enable}
                                  onChange={(checked) => patchSettings({ enable: checked })}
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} sm={16} md={9}>
                              <Form.Item
                                label={t('pages.shop.cardNumber')}
                                htmlFor="shop-card-number"
                                validateStatus={
                                  showSettingsError('cardNumber') ? 'error' : undefined
                                }
                                help={showSettingsError('cardNumber')}
                              >
                                <Input
                                  id="shop-card-number"
                                  aria-invalid={Boolean(showSettingsError('cardNumber'))}
                                  value={settings.cardNumber}
                                  onChange={(event) =>
                                    patchSettings({ cardNumber: event.target.value })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={9}>
                              <Form.Item
                                label={t('pages.shop.cardHolder')}
                                htmlFor="shop-card-holder"
                                validateStatus={
                                  showSettingsError('cardHolder') ? 'error' : undefined
                                }
                                help={showSettingsError('cardHolder')}
                              >
                                <Input
                                  id="shop-card-holder"
                                  aria-invalid={Boolean(showSettingsError('cardHolder'))}
                                  value={settings.cardHolder}
                                  onChange={(event) =>
                                    patchSettings({ cardHolder: event.target.value })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24}>
                              <Form.Item
                                label={t('pages.shop.paymentNote')}
                                htmlFor="shop-payment-note"
                                validateStatus={
                                  showSettingsError('paymentNote') ? 'error' : undefined
                                }
                                help={
                                  showSettingsError('paymentNote') ??
                                  t('pages.shop.paymentNoteHint')
                                }
                              >
                                <Input.TextArea
                                  id="shop-payment-note"
                                  aria-invalid={Boolean(showSettingsError('paymentNote'))}
                                  autoSize={{ minRows: 2, maxRows: 4 }}
                                  maxLength={300}
                                  showCount
                                  value={settings.paymentNote}
                                  onChange={(event) =>
                                    patchSettings({ paymentNote: event.target.value })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item
                                label={t('pages.shop.supportLink')}
                                htmlFor="shop-support-link"
                                validateStatus={
                                  showSettingsError('supportLink') ? 'error' : undefined
                                }
                                help={
                                  showSettingsError('supportLink') ??
                                  t('pages.shop.supportLinkHint')
                                }
                              >
                                <Input
                                  id="shop-support-link"
                                  aria-invalid={Boolean(showSettingsError('supportLink'))}
                                  placeholder="https://t.me/â€¦"
                                  value={settings.supportLink}
                                  onChange={(event) =>
                                    patchSettings({ supportLink: event.target.value })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item
                                label={t('pages.shop.brandName')}
                                htmlFor="shop-brand-name"
                                validateStatus={
                                  showSettingsError('brandName') ? 'error' : undefined
                                }
                                help={
                                  showSettingsError('brandName') ?? t('pages.shop.brandNameHint')
                                }
                              >
                                <Input
                                  id="shop-brand-name"
                                  maxLength={64}
                                  value={settings.brandName}
                                  onChange={(event) =>
                                    patchSettings({ brandName: event.target.value })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item
                                label={t('pages.shop.brandTagline')}
                                htmlFor="shop-brand-tagline"
                                validateStatus={
                                  showSettingsError('brandTagline') ? 'error' : undefined
                                }
                                help={
                                  showSettingsError('brandTagline') ??
                                  t('pages.shop.brandTaglineHint')
                                }
                              >
                                <Input
                                  id="shop-brand-tagline"
                                  maxLength={200}
                                  value={settings.brandTagline}
                                  onChange={(event) =>
                                    patchSettings({ brandTagline: event.target.value })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item
                                label={t('pages.shop.addExistingEnable')}
                                htmlFor="shop-add-existing-enable"
                              >
                                <Switch
                                  id="shop-add-existing-enable"
                                  checked={settings.addExistingEnable}
                                  onChange={(checked) =>
                                    patchSettings({ addExistingEnable: checked })
                                  }
                                />
                              </Form.Item>
                              <Form.Item
                                label={t('pages.shop.addExistingUsernameEnable')}
                                htmlFor="shop-add-existing-username"
                              >
                                <Switch
                                  id="shop-add-existing-username"
                                  checked={settings.addExistingUsernameEnable}
                                  onChange={(checked) =>
                                    patchSettings({ addExistingUsernameEnable: checked })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item
                                label={t('pages.shop.termsEnable')}
                                htmlFor="shop-terms-enable"
                              >
                                <Switch
                                  id="shop-terms-enable"
                                  checked={settings.termsEnable}
                                  onChange={(checked) => patchSettings({ termsEnable: checked })}
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24}>
                              <Form.Item
                                label={t('pages.shop.termsText')}
                                htmlFor="shop-terms-text"
                                validateStatus={
                                  showSettingsError('termsText') ? 'error' : undefined
                                }
                                help={
                                  showSettingsError('termsText') ?? t('pages.shop.termsTextHint')
                                }
                              >
                                <Input.TextArea
                                  id="shop-terms-text"
                                  autoSize={{ minRows: 3, maxRows: 8 }}
                                  maxLength={4000}
                                  showCount
                                  value={settings.termsText}
                                  onChange={(event) =>
                                    patchSettings({ termsText: event.target.value })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item
                                label={t('pages.shop.adEnable')}
                                htmlFor="shop-ad-enable"
                                help={t('pages.shop.adTextHint')}
                              >
                                <Switch
                                  id="shop-ad-enable"
                                  checked={settings.adEnable}
                                  onChange={(checked) => patchSettings({ adEnable: checked })}
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item
                                label={t('pages.shop.adButtonText')}
                                htmlFor="shop-ad-button-text"
                                validateStatus={
                                  showSettingsError('adButtonText') ? 'error' : undefined
                                }
                                help={
                                  showSettingsError('adButtonText') ??
                                  t('pages.shop.adButtonTextHint')
                                }
                              >
                                <Input
                                  id="shop-ad-button-text"
                                  maxLength={64}
                                  value={settings.adButtonText}
                                  onChange={(event) =>
                                    patchSettings({ adButtonText: event.target.value })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item
                                label={t('pages.shop.adText')}
                                htmlFor="shop-ad-text"
                                validateStatus={showSettingsError('adText') ? 'error' : undefined}
                                help={showSettingsError('adText') ?? t('pages.shop.adTextHint')}
                              >
                                <Input.TextArea
                                  id="shop-ad-text"
                                  autoSize={{ minRows: 2, maxRows: 5 }}
                                  maxLength={500}
                                  showCount
                                  value={settings.adText}
                                  onChange={(event) =>
                                    patchSettings({ adText: event.target.value })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item
                                label={t('pages.shop.adButtonUrl')}
                                htmlFor="shop-ad-button-url"
                                validateStatus={
                                  showSettingsError('adButtonUrl') ? 'error' : undefined
                                }
                                help={
                                  showSettingsError('adButtonUrl') ??
                                  t('pages.shop.adButtonUrlHint')
                                }
                              >
                                <Input
                                  id="shop-ad-button-url"
                                  maxLength={300}
                                  placeholder="https://t.me/…"
                                  value={settings.adButtonUrl}
                                  onChange={(event) =>
                                    patchSettings({ adButtonUrl: event.target.value })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item
                                label={t('pages.shop.expiredCleanupEnable')}
                                htmlFor="shop-expired-cleanup-enable"
                                help={t('pages.shop.expiredCleanupEnableHint')}
                              >
                                <Switch
                                  id="shop-expired-cleanup-enable"
                                  checked={settings.expiredCleanupEnable}
                                  onChange={(checked) =>
                                    patchSettings({ expiredCleanupEnable: checked })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item
                                label={t('pages.shop.expiredCleanupDays')}
                                htmlFor="shop-expired-cleanup-days"
                                validateStatus={
                                  showSettingsError('expiredCleanup') ? 'error' : undefined
                                }
                                help={
                                  showSettingsError('expiredCleanup') ??
                                  t('pages.shop.expiredCleanupDaysHint')
                                }
                              >
                                <InputNumber
                                  id="shop-expired-cleanup-days"
                                  min={0}
                                  max={3650}
                                  precision={0}
                                  style={{ width: '100%' }}
                                  value={settings.expiredCleanupDays}
                                  onChange={(value) =>
                                    patchSettings({
                                      expiredCleanupDays: Number(value ?? 0),
                                    })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24}>
                              <Form.Item
                                label={t('pages.shop.inbound')}
                                htmlFor="shop-inbound"
                                validateStatus={
                                  showSettingsError('inboundIds') ? 'error' : undefined
                                }
                                help={
                                  showSettingsError('inboundIds') ?? t('pages.shop.inboundHint')
                                }
                              >
                                <Select
                                  id="shop-inbound"
                                  mode="multiple"
                                  showSearch
                                  aria-label={t('pages.shop.inbound')}
                                  aria-invalid={Boolean(showSettingsError('inboundIds'))}
                                  optionFilterProp="label"
                                  tagRender={selectTagRender}
                                  value={settings.inboundIds}
                                  options={inboundOptions}
                                  onChange={(value: number[]) =>
                                    patchSettings({ inboundIds: value })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24}>
                              <Divider titlePlacement="start" plain>
                                {t('pages.shop.wallet')}
                              </Divider>
                            </Col>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.walletEnable')}
                                htmlFor="shop-wallet-enable"
                                help={t('pages.shop.walletHint')}
                              >
                                <Switch
                                  id="shop-wallet-enable"
                                  checked={settings.walletEnable}
                                  onChange={(checked) => patchSettings({ walletEnable: checked })}
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.walletAutoDeliver')}
                                htmlFor="shop-wallet-auto-deliver"
                                help={t('pages.shop.walletAutoDeliverHint')}
                              >
                                <Switch
                                  id="shop-wallet-auto-deliver"
                                  checked={settings.walletAutoDeliver}
                                  onChange={(checked) =>
                                    patchSettings({ walletAutoDeliver: checked })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item label={t('pages.shop.minTopup')} htmlFor="shop-min-topup">
                                <InputNumber
                                  id="shop-min-topup"
                                  min={0}
                                  step={10000}
                                  style={{ width: '100%' }}
                                  addonAfter={t('pages.shop.currency')}
                                  value={settings.minTopup}
                                  onChange={(value) =>
                                    patchSettings({ minTopup: Number(value ?? 0) })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.cashback')}
                                htmlFor="shop-cashback"
                                help={t('pages.shop.cashbackHint')}
                              >
                                <InputNumber
                                  id="shop-cashback"
                                  min={0}
                                  max={100}
                                  style={{ width: '100%' }}
                                  addonAfter="%"
                                  value={settings.cashbackPercent}
                                  onChange={(value) =>
                                    patchSettings({ cashbackPercent: Number(value ?? 0) })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item
                                label={t('pages.shop.topupPresets')}
                                htmlFor="shop-topup-presets"
                                validateStatus={
                                  showSettingsError('topupPresets') ? 'error' : undefined
                                }
                                help={
                                  showSettingsError('topupPresets') ??
                                  t('pages.shop.topupPresetsHint')
                                }
                              >
                                <Select
                                  id="shop-topup-presets"
                                  mode="tags"
                                  allowClear
                                  tagRender={selectTagRender}
                                  tokenSeparators={[',', ' ']}
                                  value={settings.topupPresets.map(String)}
                                  onChange={(values: string[]) =>
                                    patchSettings({
                                      topupPresets: values
                                        .map((value) => Number(value.trim()))
                                        .filter((value) => Number.isInteger(value) && value > 0),
                                    })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            {settings.walletEnable && (
                              <>
                                <Col xs={24}>
                                  <Divider titlePlacement="start" plain>
                                    {t('pages.shop.topupBonus')}
                                  </Divider>
                                </Col>
                                <Col xs={24} sm={8} md={6}>
                                  <Form.Item
                                    label={t('pages.shop.topupBonusPercent')}
                                    htmlFor="shop-topup-bonus-percent"
                                    help={
                                      showSettingsError('topupBonus') ??
                                      t('pages.shop.topupBonusPercentHint')
                                    }
                                    validateStatus={
                                      showSettingsError('topupBonus') ? 'error' : undefined
                                    }
                                  >
                                    <InputNumber
                                      id="shop-topup-bonus-percent"
                                      min={0}
                                      max={100}
                                      precision={0}
                                      style={{ width: '100%' }}
                                      addonAfter="%"
                                      value={settings.topupBonusPercent}
                                      onChange={(value) =>
                                        patchSettings({ topupBonusPercent: Number(value ?? 0) })
                                      }
                                    />
                                  </Form.Item>
                                </Col>
                                {settings.topupBonusPercent > 0 && (
                                  <>
                                    <Col xs={24} sm={8} md={6}>
                                      <Form.Item
                                        label={t('pages.shop.topupBonusMin')}
                                        htmlFor="shop-topup-bonus-min"
                                        help={
                                          showSettingsError('topupBonus') ??
                                          t('pages.shop.topupBonusMinHint')
                                        }
                                        validateStatus={
                                          showSettingsError('topupBonus') ? 'error' : undefined
                                        }
                                      >
                                        <InputNumber
                                          id="shop-topup-bonus-min"
                                          min={0}
                                          step={10000}
                                          precision={0}
                                          style={{ width: '100%' }}
                                          addonAfter={t('pages.shop.currency')}
                                          value={settings.topupBonusMin}
                                          onChange={(value) =>
                                            patchSettings({ topupBonusMin: Number(value ?? 0) })
                                          }
                                        />
                                      </Form.Item>
                                    </Col>
                                    <Col xs={24} sm={8} md={6}>
                                      <Form.Item
                                        label={t('pages.shop.topupBonusMax')}
                                        htmlFor="shop-topup-bonus-max"
                                        help={
                                          showSettingsError('topupBonus') ??
                                          t('pages.shop.topupBonusMaxHint')
                                        }
                                        validateStatus={
                                          showSettingsError('topupBonus') ? 'error' : undefined
                                        }
                                      >
                                        <InputNumber
                                          id="shop-topup-bonus-max"
                                          min={0}
                                          step={10000}
                                          precision={0}
                                          style={{ width: '100%' }}
                                          addonAfter={t('pages.shop.currency')}
                                          value={settings.topupBonusMax}
                                          onChange={(value) =>
                                            patchSettings({ topupBonusMax: Number(value ?? 0) })
                                          }
                                        />
                                      </Form.Item>
                                    </Col>
                                  </>
                                )}
                              </>
                            )}
                            <Col xs={24}>
                              <Divider titlePlacement="start" plain>
                                {t('pages.shop.promotions')}
                              </Divider>
                            </Col>
                            <Col xs={24}>
                              <Form.Item
                                label={t('pages.shop.trialEnable')}
                                htmlFor="shop-trial-enable"
                                help={showSettingsError('trial') ?? t('pages.shop.trialEnableHint')}
                                validateStatus={showSettingsError('trial') ? 'error' : undefined}
                              >
                                <Switch
                                  id="shop-trial-enable"
                                  checked={settings.trialEnable}
                                  onChange={(checked) => patchSettings({ trialEnable: checked })}
                                />
                              </Form.Item>
                            </Col>
                            {settings.trialEnable && (
                              <>
                                <Col xs={24} sm={8} md={6}>
                                  <Form.Item
                                    label={t('pages.shop.trialTraffic')}
                                    htmlFor="shop-trial-traffic"
                                    validateStatus={
                                      showSettingsError('trial') ? 'error' : undefined
                                    }
                                  >
                                    <InputNumber
                                      id="shop-trial-traffic"
                                      min={1}
                                      max={10000}
                                      precision={0}
                                      style={{ width: '100%' }}
                                      addonAfter="GB"
                                      value={settings.trialTrafficGb}
                                      onChange={(value) =>
                                        patchSettings({ trialTrafficGb: Number(value ?? 0) })
                                      }
                                    />
                                  </Form.Item>
                                </Col>
                                <Col xs={24} sm={8} md={6}>
                                  <Form.Item
                                    label={t('pages.shop.trialDays')}
                                    htmlFor="shop-trial-days"
                                    validateStatus={
                                      showSettingsError('trial') ? 'error' : undefined
                                    }
                                  >
                                    <InputNumber
                                      id="shop-trial-days"
                                      min={1}
                                      max={3650}
                                      precision={0}
                                      style={{ width: '100%' }}
                                      value={settings.trialDays}
                                      onChange={(value) =>
                                        patchSettings({ trialDays: Number(value ?? 0) })
                                      }
                                    />
                                  </Form.Item>
                                </Col>
                              </>
                            )}
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.renewEnable')}
                                htmlFor="shop-renew-enable"
                                help={t('pages.shop.renewEnableHint')}
                              >
                                <Switch
                                  id="shop-renew-enable"
                                  checked={settings.renewEnable}
                                  onChange={(checked) => patchSettings({ renewEnable: checked })}
                                />
                              </Form.Item>
                            </Col>
                            {settings.renewEnable && (
                              <Col xs={24} sm={8} md={6}>
                                <Form.Item
                                  label={t('pages.shop.renewMode')}
                                  htmlFor="shop-renew-mode"
                                  help={t('pages.shop.renewModeHint')}
                                >
                                  <Select
                                    id="shop-renew-mode"
                                    value={settings.renewMode}
                                    onChange={(value: ShopSettings['renewMode']) =>
                                      patchSettings({ renewMode: value })
                                    }
                                    options={[
                                      { value: 'add', label: t('pages.shop.renewModeAdd') },
                                      { value: 'reset', label: t('pages.shop.renewModeReset') },
                                    ]}
                                  />
                                </Form.Item>
                              </Col>
                            )}
                            <Col xs={24}>
                              <Divider titlePlacement="start" plain>
                                {t('pages.shop.payg')}
                              </Divider>
                            </Col>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.paygEnable')}
                                htmlFor="shop-payg-enable"
                                help={
                                  showSettingsError('paygPrice') ?? t('pages.shop.paygEnableHint')
                                }
                                validateStatus={
                                  showSettingsError('paygPrice') ? 'error' : undefined
                                }
                              >
                                <Switch
                                  id="shop-payg-enable"
                                  checked={settings.paygEnable}
                                  onChange={(checked) => patchSettings({ paygEnable: checked })}
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.paygBasePrice')}
                                htmlFor="shop-payg-base"
                                help={
                                  showSettingsError('paygAmounts') ??
                                  t('pages.shop.paygBasePriceHint')
                                }
                                validateStatus={
                                  showSettingsError('paygAmounts') ? 'error' : undefined
                                }
                              >
                                <InputNumber
                                  id="shop-payg-base"
                                  aria-invalid={Boolean(showSettingsError('paygAmounts'))}
                                  min={0}
                                  max={1_000_000_000}
                                  step={10000}
                                  precision={0}
                                  style={{ width: '100%' }}
                                  addonAfter={t('pages.shop.currency')}
                                  value={settings.paygBasePrice}
                                  onChange={(value) =>
                                    patchSettings({ paygBasePrice: Number(value ?? 0) })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.paygPricePerGb')}
                                htmlFor="shop-payg-per-gb"
                                validateStatus={
                                  showSettingsError('paygAmounts') ? 'error' : undefined
                                }
                              >
                                <InputNumber
                                  id="shop-payg-per-gb"
                                  aria-invalid={Boolean(showSettingsError('paygAmounts'))}
                                  min={0}
                                  max={1_000_000_000}
                                  step={1000}
                                  precision={0}
                                  style={{ width: '100%' }}
                                  addonAfter={t('pages.shop.currency')}
                                  value={settings.paygPricePerGb}
                                  onChange={(value) =>
                                    patchSettings({ paygPricePerGb: Number(value ?? 0) })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.paygPricePerDay')}
                                htmlFor="shop-payg-per-day"
                                validateStatus={
                                  showSettingsError('paygAmounts') ? 'error' : undefined
                                }
                              >
                                <InputNumber
                                  id="shop-payg-per-day"
                                  aria-invalid={Boolean(showSettingsError('paygAmounts'))}
                                  min={0}
                                  max={1_000_000_000}
                                  step={1000}
                                  precision={0}
                                  style={{ width: '100%' }}
                                  addonAfter={t('pages.shop.currency')}
                                  value={settings.paygPricePerDay}
                                  onChange={(value) =>
                                    patchSettings({ paygPricePerDay: Number(value ?? 0) })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.paygRoundTo')}
                                htmlFor="shop-payg-round"
                                help={t('pages.shop.paygRoundToHint')}
                                validateStatus={
                                  showSettingsError('paygAmounts') ? 'error' : undefined
                                }
                              >
                                <InputNumber
                                  id="shop-payg-round"
                                  aria-invalid={Boolean(showSettingsError('paygAmounts'))}
                                  min={0}
                                  max={1_000_000_000}
                                  step={1000}
                                  precision={0}
                                  style={{ width: '100%' }}
                                  addonAfter={t('pages.shop.currency')}
                                  value={settings.paygRoundTo}
                                  onChange={(value) =>
                                    patchSettings({ paygRoundTo: Number(value ?? 0) })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.paygMinGb')}
                                htmlFor="shop-payg-min-gb"
                                help={showSettingsError('paygRange')}
                                validateStatus={
                                  showSettingsError('paygRange') ? 'error' : undefined
                                }
                              >
                                <InputNumber
                                  id="shop-payg-min-gb"
                                  aria-invalid={Boolean(showSettingsError('paygRange'))}
                                  min={1}
                                  max={10000}
                                  precision={0}
                                  style={{ width: '100%' }}
                                  addonAfter="GB"
                                  value={settings.paygMinGb}
                                  onChange={(value) =>
                                    patchSettings({ paygMinGb: Number(value ?? 1) })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.paygMaxGb')}
                                htmlFor="shop-payg-max-gb"
                                validateStatus={
                                  showSettingsError('paygRange') ? 'error' : undefined
                                }
                              >
                                <InputNumber
                                  id="shop-payg-max-gb"
                                  aria-invalid={Boolean(showSettingsError('paygRange'))}
                                  min={1}
                                  max={10000}
                                  precision={0}
                                  style={{ width: '100%' }}
                                  addonAfter="GB"
                                  value={settings.paygMaxGb}
                                  onChange={(value) =>
                                    patchSettings({ paygMaxGb: Number(value ?? 1) })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.paygGbStep')}
                                htmlFor="shop-payg-gb-step"
                                help={showSettingsError('paygStep')}
                                validateStatus={showSettingsError('paygStep') ? 'error' : undefined}
                              >
                                <InputNumber
                                  id="shop-payg-gb-step"
                                  aria-invalid={Boolean(showSettingsError('paygStep'))}
                                  min={1}
                                  max={10000}
                                  precision={0}
                                  style={{ width: '100%' }}
                                  addonAfter="GB"
                                  value={settings.paygGbStep}
                                  onChange={(value) =>
                                    patchSettings({ paygGbStep: Number(value ?? 1) })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.paygMinDays')}
                                htmlFor="shop-payg-min-days"
                                validateStatus={
                                  showSettingsError('paygRange') ? 'error' : undefined
                                }
                              >
                                <InputNumber
                                  id="shop-payg-min-days"
                                  aria-invalid={Boolean(showSettingsError('paygRange'))}
                                  min={1}
                                  max={3650}
                                  precision={0}
                                  style={{ width: '100%' }}
                                  value={settings.paygMinDays}
                                  onChange={(value) =>
                                    patchSettings({ paygMinDays: Number(value ?? 1) })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.paygMaxDays')}
                                htmlFor="shop-payg-max-days"
                                validateStatus={
                                  showSettingsError('paygRange') ? 'error' : undefined
                                }
                              >
                                <InputNumber
                                  id="shop-payg-max-days"
                                  aria-invalid={Boolean(showSettingsError('paygRange'))}
                                  min={1}
                                  max={3650}
                                  precision={0}
                                  style={{ width: '100%' }}
                                  value={settings.paygMaxDays}
                                  onChange={(value) =>
                                    patchSettings({ paygMaxDays: Number(value ?? 1) })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.paygDayStep')}
                                htmlFor="shop-payg-day-step"
                                validateStatus={showSettingsError('paygStep') ? 'error' : undefined}
                              >
                                <InputNumber
                                  id="shop-payg-day-step"
                                  aria-invalid={Boolean(showSettingsError('paygStep'))}
                                  min={1}
                                  max={3650}
                                  precision={0}
                                  style={{ width: '100%' }}
                                  value={settings.paygDayStep}
                                  onChange={(value) =>
                                    patchSettings({ paygDayStep: Number(value ?? 1) })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.paygPerBuyer')}
                                htmlFor="shop-payg-per-buyer"
                                help={
                                  showSettingsError('paygPerBuyer') ??
                                  t('pages.shop.paygPerBuyerHint')
                                }
                                validateStatus={
                                  showSettingsError('paygPerBuyer') ? 'error' : undefined
                                }
                              >
                                <InputNumber
                                  id="shop-payg-per-buyer"
                                  aria-invalid={Boolean(showSettingsError('paygPerBuyer'))}
                                  min={0}
                                  max={1000}
                                  precision={0}
                                  style={{ width: '100%' }}
                                  value={settings.paygPerBuyer}
                                  onChange={(value) =>
                                    patchSettings({ paygPerBuyer: Number(value ?? 0) })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item
                                label={t('pages.shop.paygPresets')}
                                htmlFor="shop-payg-presets"
                                validateStatus={
                                  showSettingsError('paygPresets') ? 'error' : undefined
                                }
                                help={
                                  showSettingsError('paygPresets') ??
                                  t('pages.shop.paygPresetsHint')
                                }
                              >
                                <Select
                                  id="shop-payg-presets"
                                  aria-label={t('pages.shop.paygPresets')}
                                  aria-invalid={Boolean(showSettingsError('paygPresets'))}
                                  mode="tags"
                                  allowClear
                                  tagRender={selectTagRender}
                                  tokenSeparators={[',', ' ', '\n']}
                                  value={settings.paygPresets.map(
                                    (preset) => `${preset.gb}:${preset.days}`,
                                  )}
                                  onChange={(values: string[]) =>
                                    patchSettings({
                                      paygPresets: values.flatMap((value) => {
                                        const parsed = parsePaygPresetToken(value);
                                        return parsed ? [parsed] : [{ gb: 0, days: 0 }];
                                      }),
                                    })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24}>
                              <Form.Item
                                label={t('pages.shop.paygNote')}
                                htmlFor="shop-payg-note"
                                validateStatus={showSettingsError('paygNote') ? 'error' : undefined}
                                help={showSettingsError('paygNote') ?? t('pages.shop.paygNoteHint')}
                              >
                                <Input.TextArea
                                  id="shop-payg-note"
                                  aria-invalid={Boolean(showSettingsError('paygNote'))}
                                  autoSize={{ minRows: 2, maxRows: 4 }}
                                  maxLength={300}
                                  showCount
                                  value={settings.paygNote}
                                  onChange={(event) =>
                                    patchSettings({ paygNote: event.target.value })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24}>
                              <Divider titlePlacement="start" plain>
                                {t('pages.shop.referral')}
                              </Divider>
                            </Col>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.referralEnable')}
                                htmlFor="shop-referral-enable"
                                help={
                                  showSettingsError('referral') ??
                                  t('pages.shop.referralEnableHint')
                                }
                                validateStatus={showSettingsError('referral') ? 'error' : undefined}
                              >
                                <Switch
                                  id="shop-referral-enable"
                                  checked={settings.referralEnable}
                                  onChange={(checked) => patchSettings({ referralEnable: checked })}
                                />
                              </Form.Item>
                            </Col>
                            {settings.referralEnable && (
                              <>
                                <Col xs={24} sm={8} md={6}>
                                  <Form.Item
                                    label={t('pages.shop.referralMode')}
                                    htmlFor="shop-referral-mode"
                                  >
                                    <Select
                                      id="shop-referral-mode"
                                      value={settings.referralMode}
                                      onChange={(value: ShopSettings['referralMode']) =>
                                        patchSettings({ referralMode: value })
                                      }
                                      options={[
                                        {
                                          value: 'percent',
                                          label: t('pages.shop.referralModePercent'),
                                        },
                                        {
                                          value: 'fixed',
                                          label: t('pages.shop.referralModeFixed'),
                                        },
                                        {
                                          value: 'both',
                                          label: t('pages.shop.referralModeBoth'),
                                        },
                                      ]}
                                    />
                                  </Form.Item>
                                </Col>
                                {(settings.referralMode === 'percent' ||
                                  settings.referralMode === 'both') && (
                                  <Col xs={24} sm={8} md={6}>
                                    <Form.Item
                                      label={t('pages.shop.referralPercent')}
                                      htmlFor="shop-referral-percent"
                                      validateStatus={
                                        showSettingsError('referral') ? 'error' : undefined
                                      }
                                    >
                                      <InputNumber
                                        id="shop-referral-percent"
                                        min={1}
                                        max={100}
                                        precision={0}
                                        style={{ width: '100%' }}
                                        addonAfter="%"
                                        value={settings.referralPercent}
                                        onChange={(value) =>
                                          patchSettings({ referralPercent: Number(value ?? 0) })
                                        }
                                      />
                                    </Form.Item>
                                  </Col>
                                )}
                                {(settings.referralMode === 'fixed' ||
                                  settings.referralMode === 'both') && (
                                  <Col xs={24} sm={8} md={6}>
                                    <Form.Item
                                      label={t('pages.shop.referralFixed')}
                                      htmlFor="shop-referral-fixed"
                                      validateStatus={
                                        showSettingsError('referral') ? 'error' : undefined
                                      }
                                    >
                                      <InputNumber
                                        id="shop-referral-fixed"
                                        min={1}
                                        style={{ width: '100%' }}
                                        addonAfter={t('pages.shop.currency')}
                                        value={settings.referralFixed}
                                        onChange={(value) =>
                                          patchSettings({ referralFixed: Number(value ?? 0) })
                                        }
                                      />
                                    </Form.Item>
                                  </Col>
                                )}
                                <Col xs={24} sm={8} md={6}>
                                  <Form.Item
                                    label={t('pages.shop.referralNewUserCredit')}
                                    htmlFor="shop-referral-new-user"
                                    help={t('pages.shop.referralNewUserCreditHint')}
                                  >
                                    <InputNumber
                                      id="shop-referral-new-user"
                                      min={0}
                                      style={{ width: '100%' }}
                                      addonAfter={t('pages.shop.currency')}
                                      value={settings.referralNewUserCredit}
                                      onChange={(value) =>
                                        patchSettings({
                                          referralNewUserCredit: Number(value ?? 0),
                                        })
                                      }
                                    />
                                  </Form.Item>
                                </Col>
                              </>
                            )}
                            <Col xs={24}>
                              <Divider titlePlacement="start" plain>
                                {t('pages.shop.reminders')}
                              </Divider>
                            </Col>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.reminderEnable')}
                                htmlFor="shop-reminder-enable"
                                help={
                                  showSettingsError('reminder') ??
                                  t('pages.shop.reminderEnableHint')
                                }
                                validateStatus={showSettingsError('reminder') ? 'error' : undefined}
                              >
                                <Switch
                                  id="shop-reminder-enable"
                                  checked={settings.reminderEnable}
                                  onChange={(checked) => patchSettings({ reminderEnable: checked })}
                                />
                              </Form.Item>
                            </Col>
                            {settings.reminderEnable && (
                              <>
                                <Col xs={24} sm={8} md={6}>
                                  <Form.Item
                                    label={t('pages.shop.reminderTrafficPercent')}
                                    htmlFor="shop-reminder-traffic"
                                    help={t('pages.shop.reminderTrafficPercentHint')}
                                    validateStatus={
                                      showSettingsError('reminder') ? 'error' : undefined
                                    }
                                  >
                                    <InputNumber
                                      id="shop-reminder-traffic"
                                      min={0}
                                      max={99}
                                      precision={0}
                                      style={{ width: '100%' }}
                                      addonAfter="%"
                                      value={settings.reminderTrafficPercent}
                                      onChange={(value) =>
                                        patchSettings({
                                          reminderTrafficPercent: Number(value ?? 0),
                                        })
                                      }
                                    />
                                  </Form.Item>
                                </Col>
                                <Col xs={24} sm={8} md={6}>
                                  <Form.Item
                                    label={t('pages.shop.reminderExpiryDays')}
                                    htmlFor="shop-reminder-expiry"
                                    help={t('pages.shop.reminderExpiryDaysHint')}
                                    validateStatus={
                                      showSettingsError('reminder') ? 'error' : undefined
                                    }
                                  >
                                    <InputNumber
                                      id="shop-reminder-expiry"
                                      min={0}
                                      max={60}
                                      precision={0}
                                      style={{ width: '100%' }}
                                      value={settings.reminderExpiryDays}
                                      onChange={(value) =>
                                        patchSettings({ reminderExpiryDays: Number(value ?? 0) })
                                      }
                                    />
                                  </Form.Item>
                                </Col>
                              </>
                            )}
                            <Col xs={24}>
                              <Divider titlePlacement="start" plain>
                                {t('pages.shop.dailyReport')}
                              </Divider>
                            </Col>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.reportEnable')}
                                htmlFor="shop-report-enable"
                                help={
                                  showSettingsError('report') ?? t('pages.shop.reportEnableHint')
                                }
                                validateStatus={showSettingsError('report') ? 'error' : undefined}
                              >
                                <Switch
                                  id="shop-report-enable"
                                  checked={settings.reportEnable}
                                  onChange={(checked) => patchSettings({ reportEnable: checked })}
                                />
                              </Form.Item>
                            </Col>
                            {settings.reportEnable && (
                              <Col xs={24} sm={8} md={6}>
                                <Form.Item
                                  label={t('pages.shop.reportHour')}
                                  htmlFor="shop-report-hour"
                                  help={
                                    showSettingsError('report') ?? t('pages.shop.reportHourHint')
                                  }
                                  validateStatus={showSettingsError('report') ? 'error' : undefined}
                                >
                                  <InputNumber
                                    id="shop-report-hour"
                                    min={0}
                                    max={23}
                                    precision={0}
                                    style={{ width: '100%' }}
                                    value={settings.reportHour}
                                    onChange={(value) =>
                                      patchSettings({ reportHour: Number(value ?? 0) })
                                    }
                                  />
                                </Form.Item>
                              </Col>
                            )}
                            <Col xs={24}>
                              <Divider titlePlacement="start" plain>
                                {t('pages.shop.loyalty')}
                              </Divider>
                            </Col>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.loyaltyEnable')}
                                htmlFor="shop-loyalty-enable"
                                help={
                                  showSettingsError('loyalty') ?? t('pages.shop.loyaltyEnableHint')
                                }
                                validateStatus={showSettingsError('loyalty') ? 'error' : undefined}
                              >
                                <Switch
                                  id="shop-loyalty-enable"
                                  checked={settings.loyaltyEnable}
                                  onChange={(checked) => patchSettings({ loyaltyEnable: checked })}
                                />
                              </Form.Item>
                            </Col>
                            {settings.loyaltyEnable && (
                              <>
                                <Col xs={24} sm={8} md={6}>
                                  <Form.Item
                                    label={t('pages.shop.loyaltyOrders')}
                                    htmlFor="shop-loyalty-orders"
                                    help={t('pages.shop.loyaltyOrdersHint')}
                                    validateStatus={
                                      showSettingsError('loyalty') ? 'error' : undefined
                                    }
                                  >
                                    <InputNumber
                                      id="shop-loyalty-orders"
                                      min={1}
                                      max={1000}
                                      precision={0}
                                      style={{ width: '100%' }}
                                      value={settings.loyaltyOrders}
                                      onChange={(value) =>
                                        patchSettings({ loyaltyOrders: Number(value ?? 0) })
                                      }
                                    />
                                  </Form.Item>
                                </Col>
                                <Col xs={24} sm={8} md={6}>
                                  <Form.Item
                                    label={t('pages.shop.loyaltyPercent')}
                                    htmlFor="shop-loyalty-percent"
                                    help={t('pages.shop.loyaltyPercentHint')}
                                    validateStatus={
                                      showSettingsError('loyalty') ? 'error' : undefined
                                    }
                                  >
                                    <InputNumber
                                      id="shop-loyalty-percent"
                                      min={1}
                                      max={90}
                                      precision={0}
                                      style={{ width: '100%' }}
                                      addonAfter="%"
                                      value={settings.loyaltyPercent}
                                      onChange={(value) =>
                                        patchSettings({ loyaltyPercent: Number(value ?? 0) })
                                      }
                                    />
                                  </Form.Item>
                                </Col>
                              </>
                            )}
                            <Col xs={24}>
                              <Divider titlePlacement="start" plain>
                                {t('pages.shop.sale')}
                              </Divider>
                            </Col>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.saleEnable')}
                                htmlFor="shop-sale-enable"
                                help={showSettingsError('sale') ?? t('pages.shop.saleEnableHint')}
                                validateStatus={showSettingsError('sale') ? 'error' : undefined}
                              >
                                <Switch
                                  id="shop-sale-enable"
                                  checked={settings.saleEnable}
                                  onChange={(checked) => patchSettings({ saleEnable: checked })}
                                />
                              </Form.Item>
                            </Col>
                            {settings.saleEnable && (
                              <>
                                <Col xs={24} sm={8} md={6}>
                                  <Form.Item
                                    label={t('pages.shop.salePercent')}
                                    htmlFor="shop-sale-percent"
                                    help={
                                      showSettingsError('sale') ?? t('pages.shop.salePercentHint')
                                    }
                                    validateStatus={showSettingsError('sale') ? 'error' : undefined}
                                  >
                                    <InputNumber
                                      id="shop-sale-percent"
                                      min={1}
                                      max={90}
                                      precision={0}
                                      style={{ width: '100%' }}
                                      addonAfter="%"
                                      value={settings.salePercent}
                                      onChange={(value) =>
                                        patchSettings({ salePercent: Number(value ?? 0) })
                                      }
                                    />
                                  </Form.Item>
                                </Col>
                                <Col xs={24} sm={12} md={6}>
                                  <Form.Item
                                    label={t('pages.shop.saleStartsAt')}
                                    htmlFor="shop-sale-starts-at"
                                    help={
                                      showSettingsError('sale') ?? t('pages.shop.saleStartsAtHint')
                                    }
                                    validateStatus={showSettingsError('sale') ? 'error' : undefined}
                                  >
                                    <DateTimePicker
                                      id="shop-sale-starts-at"
                                      value={
                                        settings.saleStartsAt ? dayjs(settings.saleStartsAt) : null
                                      }
                                      onChange={(next) =>
                                        patchSettings({ saleStartsAt: next ? next.valueOf() : 0 })
                                      }
                                    />
                                  </Form.Item>
                                </Col>
                                <Col xs={24} sm={12} md={6}>
                                  <Form.Item
                                    label={t('pages.shop.saleEndsAt')}
                                    htmlFor="shop-sale-ends-at"
                                    help={
                                      showSettingsError('sale') ?? t('pages.shop.saleEndsAtHint')
                                    }
                                    validateStatus={showSettingsError('sale') ? 'error' : undefined}
                                  >
                                    <DateTimePicker
                                      id="shop-sale-ends-at"
                                      value={
                                        settings.saleEndsAt ? dayjs(settings.saleEndsAt) : null
                                      }
                                      onChange={(next) =>
                                        patchSettings({ saleEndsAt: next ? next.valueOf() : 0 })
                                      }
                                    />
                                  </Form.Item>
                                </Col>
                              </>
                            )}
                            <Col xs={24}>
                              <Divider titlePlacement="start" plain>
                                {t('pages.shop.channelGate')}
                              </Divider>
                            </Col>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.channelGateEnable')}
                                htmlFor="shop-channel-gate-enable"
                                help={
                                  showSettingsError('channelGate') ??
                                  t('pages.shop.channelGateEnableHint')
                                }
                                validateStatus={
                                  showSettingsError('channelGate') ? 'error' : undefined
                                }
                              >
                                <Switch
                                  id="shop-channel-gate-enable"
                                  checked={settings.channelGateEnable}
                                  onChange={(checked) =>
                                    patchSettings({ channelGateEnable: checked })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            {settings.channelGateEnable && (
                              <>
                                <Col xs={24} sm={8} md={6}>
                                  <Form.Item
                                    label={t('pages.shop.channelGateId')}
                                    htmlFor="shop-channel-gate-id"
                                    help={
                                      showSettingsError('channelGate') ??
                                      t('pages.shop.channelGateIdHint')
                                    }
                                    validateStatus={
                                      showSettingsError('channelGate') ? 'error' : undefined
                                    }
                                  >
                                    <Input
                                      id="shop-channel-gate-id"
                                      placeholder="@mychannel"
                                      value={settings.channelGateId}
                                      onChange={(event) =>
                                        patchSettings({ channelGateId: event.target.value })
                                      }
                                    />
                                  </Form.Item>
                                </Col>
                                <Col xs={24} sm={8} md={6}>
                                  <Form.Item
                                    label={t('pages.shop.channelGateLink')}
                                    htmlFor="shop-channel-gate-link"
                                    help={
                                      showSettingsError('channelGate') ??
                                      t('pages.shop.channelGateLinkHint')
                                    }
                                    validateStatus={
                                      showSettingsError('channelGate') ? 'error' : undefined
                                    }
                                  >
                                    <Input
                                      id="shop-channel-gate-link"
                                      placeholder="https://t.me/+invite"
                                      value={settings.channelGateLink}
                                      onChange={(event) =>
                                        patchSettings({ channelGateLink: event.target.value })
                                      }
                                    />
                                  </Form.Item>
                                </Col>
                              </>
                            )}
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.lowStock')}
                                htmlFor="shop-low-stock"
                                help={t('pages.shop.lowStockHint')}
                              >
                                <InputNumber
                                  id="shop-low-stock"
                                  min={0}
                                  precision={0}
                                  style={{ width: '100%' }}
                                  value={settings.lowStockThreshold}
                                  onChange={(value) =>
                                    patchSettings({ lowStockThreshold: Number(value ?? 0) })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.unpaidHours')}
                                htmlFor="shop-unpaid-hours"
                                help={
                                  showSettingsError('unpaidHours') ??
                                  t('pages.shop.unpaidHoursHint')
                                }
                                validateStatus={
                                  showSettingsError('unpaidHours') ? 'error' : undefined
                                }
                              >
                                <InputNumber
                                  id="shop-unpaid-hours"
                                  min={0}
                                  max={720}
                                  precision={0}
                                  style={{ width: '100%' }}
                                  value={settings.unpaidHours}
                                  onChange={(value) =>
                                    patchSettings({ unpaidHours: Number(value ?? 0) })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.receiptNudgeMinutes')}
                                htmlFor="shop-receipt-nudge"
                                help={
                                  showSettingsError('receiptNudge') ??
                                  t('pages.shop.receiptNudgeMinutesHint')
                                }
                                validateStatus={
                                  showSettingsError('receiptNudge') ? 'error' : undefined
                                }
                              >
                                <InputNumber
                                  id="shop-receipt-nudge"
                                  min={0}
                                  max={1440}
                                  precision={0}
                                  style={{ width: '100%' }}
                                  addonAfter={t('pages.shop.receiptNudge')}
                                  value={settings.receiptNudgeMinutes}
                                  onChange={(value) =>
                                    patchSettings({ receiptNudgeMinutes: Number(value ?? 0) })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={18}>
                              <Form.Item
                                label={t('pages.shop.blockedBuyers')}
                                htmlFor="shop-blocked-buyers"
                                help={t('pages.shop.blockedHint')}
                              >
                                <Select
                                  id="shop-blocked-buyers"
                                  mode="tags"
                                  allowClear
                                  tagRender={selectTagRender}
                                  tokenSeparators={[',', ' ']}
                                  value={settings.blockedBuyers.map(String)}
                                  onChange={(values: string[]) =>
                                    patchSettings({
                                      blockedBuyers: values
                                        .map((value) => Number(value.trim()))
                                        .filter((value) => Number.isFinite(value) && value > 0),
                                    })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={18}>
                              <Form.Item
                                label={t('pages.shop.rejectReasons')}
                                htmlFor="shop-reject-reasons"
                                validateStatus={
                                  showSettingsError('rejectReasons') ? 'error' : undefined
                                }
                                help={
                                  showSettingsError('rejectReasons') ??
                                  t('pages.shop.rejectReasonsHint')
                                }
                              >
                                <Select
                                  id="shop-reject-reasons"
                                  mode="tags"
                                  allowClear
                                  tagRender={selectTagRender}
                                  value={settings.rejectReasons}
                                  onChange={(values: string[]) =>
                                    patchSettings({
                                      rejectReasons: values.map((value) => value.trim()),
                                    })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={18}>
                              <Form.Item
                                label={t('pages.shop.deliverNotes')}
                                htmlFor="shop-deliver-notes"
                                validateStatus={
                                  showSettingsError('deliverNotes') ? 'error' : undefined
                                }
                                help={
                                  showSettingsError('deliverNotes') ??
                                  t('pages.shop.deliverNotesHint')
                                }
                              >
                                <Select
                                  id="shop-deliver-notes"
                                  mode="tags"
                                  allowClear
                                  tagRender={selectTagRender}
                                  value={settings.deliverNotes}
                                  onChange={(values: string[]) =>
                                    patchSettings({
                                      deliverNotes: values.map((value) => value.trim()),
                                    })
                                  }
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24}>
                              <Divider titlePlacement="start" plain>
                                {t('pages.shop.feedback')}
                              </Divider>
                            </Col>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.feedbackEnable')}
                                htmlFor="shop-feedback-enable"
                                help={t('pages.shop.feedbackEnableHint')}
                              >
                                <Switch
                                  id="shop-feedback-enable"
                                  checked={settings.feedbackEnable}
                                  onChange={(checked) => patchSettings({ feedbackEnable: checked })}
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} sm={8} md={6}>
                              <Form.Item
                                label={t('pages.shop.feedbackDelay')}
                                htmlFor="shop-feedback-delay"
                                validateStatus={showSettingsError('feedback') ? 'error' : undefined}
                                help={
                                  showSettingsError('feedback') ?? t('pages.shop.feedbackDelayHint')
                                }
                              >
                                <InputNumber
                                  id="shop-feedback-delay"
                                  min={1}
                                  max={720}
                                  precision={0}
                                  style={{ width: '100%' }}
                                  disabled={!settings.feedbackEnable}
                                  value={settings.feedbackDelayHours}
                                  onChange={(value) =>
                                    patchSettings({ feedbackDelayHours: Number(value ?? 0) })
                                  }
                                />
                              </Form.Item>
                            </Col>
                          </Row>
                          {showSettingsError('plans') && (
                            <Typography.Text type="danger" role="alert">
                              {showSettingsError('plans')}
                            </Typography.Text>
                          )}
                        </Form>
                      </Card>
                    </Col>
                  )}

                  {tab === 'payg' && (
                    <Col span={24}>
                      <ShopUsagePayg />
                    </Col>
                  )}

                  {tab === 'wallet' && settings.walletEnable && (
                    <Col span={24}>
                      <ShopTopups />
                    </Col>
                  )}

                  {tab === 'plans' && (
                    <Col span={24}>
                      <Card
                        size="small"
                        hoverable
                        title={
                          <div className="card-toolbar">
                            <Button
                              type="primary"
                              icon={<PlusOutlined aria-hidden />}
                              onClick={() => openPlanModal()}
                            >
                              {!isMobile && t('pages.shop.addPlan')}
                            </Button>
                          </div>
                        }
                        extra={
                          <Typography.Text type="secondary">
                            {t('pages.shop.plansHint')}
                            <br />
                            {t('pages.shop.planOrderHint')}
                          </Typography.Text>
                        }
                      >
                        {plansQuery.isError && (
                          <Alert
                            type="error"
                            showIcon
                            style={{ marginBottom: 12 }}
                            title={
                              plansQuery.error instanceof Error
                                ? plansQuery.error.message
                                : t('somethingWentWrong')
                            }
                            action={
                              <Button size="small" onClick={() => void plansQuery.refetch()}>
                                {t('refresh')}
                              </Button>
                            }
                          />
                        )}
                        <Table<ShopPlan>
                          rowKey="id"
                          columns={planColumns}
                          dataSource={plans}
                          loading={plansQuery.isFetching}
                          pagination={false}
                          size="small"
                          scroll={{ x: 900 }}
                          locale={{
                            emptyText: (
                              <div className="card-empty">
                                <TagsOutlined
                                  aria-hidden
                                  style={{ fontSize: 28, marginBottom: 8 }}
                                />
                                <div>{t('pages.shop.noPlans')}</div>
                              </div>
                            ),
                          }}
                        />
                      </Card>
                    </Col>
                  )}

                  {tab === 'coupons' && (
                    <Col span={24}>
                      <ShopDiscounts plans={plans} />
                    </Col>
                  )}

                  {tab === 'orders' && (
                    <Col span={24}>
                      <Card
                        size="small"
                        hoverable
                        title={
                          <Space size={12} wrap>
                            <span>{t('pages.shop.orders')}</span>
                            <Tag color="gold" style={{ margin: 0 }}>
                              {pendingOrders} {t('pages.shop.statusPending')}
                            </Tag>
                          </Space>
                        }
                        extra={
                          <div className="card-toolbar">
                            <Segmented
                              size="small"
                              value={statusFilter}
                              onChange={(value) => setStatusFilter(value as typeof statusFilter)}
                              options={[
                                { value: 'all', label: t('all') },
                                {
                                  value: 'awaiting_receipt',
                                  label: t('pages.shop.statusAwaitingReceipt'),
                                },
                                { value: 'pending', label: t('pages.shop.statusPending') },
                                { value: 'approved', label: t('pages.shop.statusApproved') },
                                { value: 'rejected', label: t('pages.shop.statusRejected') },
                                { value: 'canceled', label: t('pages.shop.statusCanceled') },
                              ]}
                            />
                            <Button
                              icon={<ReloadOutlined aria-hidden />}
                              loading={ordersQuery.isFetching || statsQuery.isFetching}
                              onClick={() => {
                                void queryClient.invalidateQueries({ queryKey: shopKeys.orders });
                                void queryClient.invalidateQueries({ queryKey: shopKeys.stats });
                              }}
                            >
                              {!isMobile && t('pages.shop.refresh')}
                            </Button>
                          </div>
                        }
                      >
                        {ordersQuery.isError ? (
                          <Alert
                            type="error"
                            showIcon
                            title={
                              ordersQuery.error instanceof Error
                                ? ordersQuery.error.message
                                : t('somethingWentWrong')
                            }
                            action={
                              <Button size="small" onClick={() => void ordersQuery.refetch()}>
                                {t('refresh')}
                              </Button>
                            }
                          />
                        ) : (
                          <Table<ShopOrder>
                            rowKey="id"
                            columns={orderColumns}
                            dataSource={filteredOrders}
                            loading={ordersQuery.isFetching}
                            size="small"
                            scroll={{ x: 1080 }}
                            pagination={{
                              pageSize: 10,
                              hideOnSinglePage: true,
                              showSizeChanger: false,
                            }}
                            locale={{
                              emptyText: (
                                <div className="card-empty">
                                  <CheckCircleOutlined
                                    aria-hidden
                                    style={{ fontSize: 28, marginBottom: 8 }}
                                  />
                                  <div>{t('pages.shop.noOrders')}</div>
                                </div>
                              ),
                            }}
                          />
                        )}
                        <Typography.Text
                          type="secondary"
                          style={{ display: 'block', marginTop: 12 }}
                        >
                          <UnorderedListOutlined aria-hidden />{' '}
                          {t('pages.shop.orderCount', { count: displayOrders })}
                        </Typography.Text>
                      </Card>
                    </Col>
                  )}
                </Row>
              )}
            </Spin>
          </Layout.Content>
        </Layout>

        <Modal
          open={planModalOpen}
          title={planTarget ? t('pages.shop.planModalEdit') : t('pages.shop.planModalAdd')}
          okText={planTarget ? t('save') : t('create')}
          cancelText={t('cancel')}
          confirmLoading={planSaving}
          mask={{ closable: false }}
          onOk={() => void savePlan()}
          onCancel={closePlanModal}
          destroyOnHidden
          width={560}
        >
          <Form form={planForm} layout="vertical" requiredMark preserve={false}>
            <Form.Item
              name="category"
              label={t('pages.shop.planCategory')}
              rules={[{ max: 64, message: t('pages.shop.errCategory') }]}
            >
              <AutoComplete
                options={categoryOptions}
                placeholder={t('pages.shop.planCategoryPlaceholder')}
                allowClear
                filterOption={(input, option) =>
                  String(option?.value ?? '')
                    .toLowerCase()
                    .includes(input.toLowerCase())
                }
              />
            </Form.Item>
            <Row gutter={16}>
              <Col xs={24} sm={6}>
                <Form.Item
                  name="trafficGb"
                  label={t('pages.shop.planTraffic')}
                  rules={[
                    { required: true, message: t('pages.shop.errTraffic') },
                    { type: 'number', min: 1, max: 10000, message: t('pages.shop.errTraffic') },
                  ]}
                >
                  <InputNumber
                    min={1}
                    max={10000}
                    precision={0}
                    style={{ width: '100%' }}
                    addonAfter="GB"
                  />
                </Form.Item>
              </Col>
              <Col xs={24} sm={6}>
                <Form.Item
                  name="days"
                  label={t('pages.shop.planDays')}
                  rules={[
                    { required: true, message: t('pages.shop.errDays') },
                    { type: 'number', min: 1, max: 3650, message: t('pages.shop.errDays') },
                  ]}
                >
                  <InputNumber min={1} max={3650} precision={0} style={{ width: '100%' }} />
                </Form.Item>
              </Col>
              <Col xs={24} sm={6}>
                <Form.Item
                  name="price"
                  label={t('pages.shop.planPrice')}
                  rules={[
                    { required: true, message: t('pages.shop.errPrice') },
                    { type: 'number', min: 0, message: t('pages.shop.errPrice') },
                  ]}
                >
                  <InputNumber
                    min={0}
                    precision={0}
                    style={{ width: '100%' }}
                    addonAfter={t('pages.shop.currency')}
                  />
                </Form.Item>
              </Col>
              <Col xs={24} sm={6}>
                <Form.Item
                  name="perBuyer"
                  label={t('pages.shop.planPerBuyer')}
                  rules={[
                    { type: 'number', min: 0, max: 1000, message: t('pages.shop.errPerBuyer') },
                  ]}
                  extra={t('pages.shop.planPerBuyerHint')}
                >
                  <InputNumber min={0} max={1000} precision={0} style={{ width: '100%' }} />
                </Form.Item>
              </Col>
              <Col xs={24} sm={6}>
                <Form.Item
                  name="stock"
                  label={t('pages.shop.planStock')}
                  rules={[
                    { type: 'number', min: 0, max: 100000, message: t('pages.shop.errStock') },
                  ]}
                  extra={t('pages.shop.planStockHint')}
                >
                  <InputNumber min={0} max={100000} precision={0} style={{ width: '100%' }} />
                </Form.Item>
              </Col>
            </Row>
            <Row gutter={16}>
              <Col xs={24} sm={12}>
                <Form.Item
                  name="sellFrom"
                  label={t('pages.shop.planSellFrom')}
                  extra={t('pages.shop.planSellFromHint')}
                  getValueProps={(value: number) => ({ value: value ? dayjs(value) : null })}
                  normalize={(value: Dayjs | null) => (value ? value.valueOf() : 0)}
                >
                  <PlanDateTimePicker id="shop-plan-sell-from" />
                </Form.Item>
              </Col>
              <Col xs={24} sm={12}>
                <Form.Item
                  name="sellUntil"
                  label={t('pages.shop.planSellUntil')}
                  extra={t('pages.shop.planSellUntilHint')}
                  getValueProps={(value: number) => ({ value: value ? dayjs(value) : null })}
                  normalize={(value: Dayjs | null) => (value ? value.valueOf() : 0)}
                >
                  <PlanDateTimePicker id="shop-plan-sell-until" />
                </Form.Item>
              </Col>
            </Row>
            <Form.Item
              name="note"
              label={t('pages.shop.planNote')}
              extra={t('pages.shop.planNoteHint')}
              rules={[{ max: 120, message: t('pages.shop.errPlanNote') }]}
            >
              <Input id="shop-plan-note" maxLength={120} showCount allowClear />
            </Form.Item>
            <Form.Item
              name="enabled"
              label={t('pages.shop.planStatus')}
              valuePropName="checked"
              extra={t('pages.shop.plansHint')}
            >
              <Switch
                checkedChildren={t('pages.shop.planEnabled')}
                unCheckedChildren={t('pages.shop.planDisabled')}
              />
            </Form.Item>
          </Form>
        </Modal>
      </Layout>
    </ConfigProvider>
  );
}
