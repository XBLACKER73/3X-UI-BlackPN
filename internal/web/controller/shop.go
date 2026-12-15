package controller

import (
	"errors"
	"strconv"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service/tgbot"

	"github.com/gin-gonic/gin"
)

// ShopController edits the Telegram shop from the panel: its settings, its
// plans and the orders waiting for an admin.
type ShopController struct {
	shopService service.ShopService
}

func NewShopController(g *gin.RouterGroup) *ShopController {
	a := &ShopController{}
	a.initRouter(g)
	return a
}

func (a *ShopController) initRouter(g *gin.RouterGroup) {
	g.GET("/config", a.getConfig)
	g.POST("/config", a.saveConfig)
	g.GET("/plans", a.plans)
	g.POST("/plans", a.createPlan)
	g.POST("/plans/:id/update", a.updatePlan)
	g.POST("/plans/:id/delete", a.deletePlan)
	g.POST("/plans/:id/move", a.movePlan)
	g.GET("/orders", a.orders)
	g.GET("/stats", a.stats)
	g.POST("/orders/:id/approve", a.approve)
	g.POST("/orders/:id/reject", a.reject)
	g.GET("/topups", a.topups)
	g.POST("/topups/:id/approve", a.approveTopup)
	g.POST("/topups/:id/reject", a.rejectTopup)
	g.GET("/discounts", a.discounts)
	g.POST("/discounts", a.saveDiscount)
	g.POST("/discounts/:id/toggle", a.toggleDiscount)
	g.POST("/discounts/:id/delete", a.deleteDiscount)
	g.GET("/payg-usage", a.getUsagePaygSettings)
	g.POST("/payg-usage", a.saveUsagePaygSettings)
	g.GET("/payg-usage/subscriptions", a.usagePaygSubscriptions)
	g.GET("/payg-usage/invoices", a.usagePaygInvoices)
	g.POST("/payg-usage/subscriptions/:id/suspend", a.suspendUsagePayg)
	g.POST("/payg-usage/subscriptions/:id/resume", a.resumeUsagePayg)
}

func (a *ShopController) getUsagePaygSettings(c *gin.Context) {
	settings, err := service.GetUsagePaygSettings()
	if err != nil {
		jsonMsg(c, "failed to load usage PayG settings", err)
		return
	}
	jsonObj(c, settings, nil)
}

func (a *ShopController) saveUsagePaygSettings(c *gin.Context) {
	var body service.UsagePaygSettings
	if err := c.ShouldBindJSON(&body); err != nil {
		jsonMsg(c, "invalid usage PayG settings", err)
		return
	}
	if err := service.SaveUsagePaygSettings(body); err != nil {
		jsonMsg(c, "failed to save usage PayG settings", err)
		return
	}
	saved, err := service.GetUsagePaygSettings()
	if err != nil {
		jsonMsg(c, "failed to save usage PayG settings", err)
		return
	}
	jsonMsgObj(c, "Usage PayG settings saved", saved, nil)
}

func (a *ShopController) usagePaygSubscriptions(c *gin.Context) {
	rows, err := a.shopService.ListPaygSubscriptions(0)
	if err != nil {
		jsonMsg(c, "failed to load usage PayG services", err)
		return
	}
	jsonObj(c, rows, nil)
}

func (a *ShopController) usagePaygInvoices(c *gin.Context) {
	serviceID, _ := strconv.Atoi(c.Query("serviceId"))
	tgUserID, _ := strconv.ParseInt(c.Query("tgUserId"), 10, 64)
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	rows, err := a.shopService.PaygInvoices(serviceID, tgUserID, limit)
	if err != nil {
		jsonMsg(c, "failed to load usage PayG invoices", err)
		return
	}
	jsonObj(c, rows, nil)
}

func (a *ShopController) suspendUsagePayg(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		jsonMsg(c, "invalid service id", errors.New("bad id"))
		return
	}
	if err := a.shopService.SuspendPaygSubscription(id); err != nil {
		jsonMsg(c, "failed to suspend usage PayG service", err)
		return
	}
	jsonMsg(c, "usage PayG service suspended", nil)
}

func (a *ShopController) resumeUsagePayg(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		jsonMsg(c, "invalid service id", errors.New("bad id"))
		return
	}
	if err := a.shopService.ResumePaygSubscription(id); err != nil {
		jsonMsg(c, "failed to resume usage PayG service", err)
		return
	}
	jsonMsg(c, "usage PayG service resumed", nil)
}

func (a *ShopController) getConfig(c *gin.Context) {
	cfg, err := a.shopService.GetConfig()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.load"), err)
		return
	}
	// Settings and plans have their own endpoints: a plan editor saves one
	// plan, and saving the card details must never race it.
	jsonObj(c, &cfg.ShopSettings, nil)
}

func (a *ShopController) saveConfig(c *gin.Context) {
	var body service.ShopSettings
	if err := c.ShouldBindJSON(&body); err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.save"), err)
		return
	}
	if err := a.shopService.SaveSettings(body); err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.save"), err)
		return
	}
	jsonMsgObj(c, I18nWeb(c, "pages.shop.toasts.save"), body, nil)
}

func (a *ShopController) plans(c *gin.Context) {
	plans, err := a.shopService.ListPlans()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.load"), err)
		return
	}
	jsonObj(c, plans, nil)
}

func (a *ShopController) createPlan(c *gin.Context) {
	var body service.ShopPlan
	if err := c.ShouldBindJSON(&body); err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.planCreate"), err)
		return
	}
	plan, err := a.shopService.CreatePlan(body)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.planCreate"), err)
		return
	}
	jsonMsgObj(c, I18nWeb(c, "pages.shop.toasts.planCreate"), plan, nil)
}

func (a *ShopController) updatePlan(c *gin.Context) {
	id := c.Param("id")
	var body service.ShopPlan
	if err := c.ShouldBindJSON(&body); err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.planSave"), err)
		return
	}
	plan, err := a.shopService.UpdatePlan(id, body)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.planSave"), err)
		return
	}
	jsonMsgObj(c, I18nWeb(c, "pages.shop.toasts.planSave"), plan, nil)
}

func (a *ShopController) deletePlan(c *gin.Context) {
	if err := a.shopService.DeletePlan(c.Param("id")); err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.planDelete"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.shop.toasts.planDelete"), nil)
}

// movePlan shifts a plan one place in the saved order, which is the order the
// bot draws its buttons in. The body names the direction: "up" or "down".
func (a *ShopController) movePlan(c *gin.Context) {
	var body struct {
		Direction string `json:"direction"`
	}
	_ = c.ShouldBindJSON(&body)
	up := body.Direction != "down"
	if err := a.shopService.MovePlan(c.Param("id"), up); err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.planMove"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.shop.toasts.planMove"), nil)
}

func (a *ShopController) orders(c *gin.Context) {
	orders, err := a.shopService.AllOrders(200)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.load"), err)
		return
	}
	jsonObj(c, orders, nil)
}

func (a *ShopController) stats(c *gin.Context) {
	stats, err := a.shopService.GetStats()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.load"), err)
		return
	}
	jsonObj(c, stats, nil)
}

// approve delivers an order from the panel through the same code path as the
// bot, then sends the buyer the links when the bot is running.
func (a *ShopController) approve(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.approve"), err)
		return
	}
	// The body is optional: a bare click from an older panel still approves, it
	// just has no note to pass on.
	var body struct {
		Note string `json:"note"`
	}
	_ = c.ShouldBindJSON(&body)
	order, err := a.shopService.ApproveOrderWithNote(id, body.Note)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.approve"), err)
		return
	}
	tgbot.NotifyShopOrderDelivered(order)
	tgbot.NotifyShopLowStock(order.PlanId)
	jsonMsgObj(c, I18nWeb(c, "pages.shop.toasts.approve"), order, nil)
}

func (a *ShopController) reject(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.reject"), err)
		return
	}
	// The body is optional: a bare click from an older panel still rejects, it
	// just has no note to pass on.
	var body struct {
		Reason string `json:"reason"`
	}
	_ = c.ShouldBindJSON(&body)
	order, orderErr := a.shopService.GetOrder(id)
	rejected, err := a.shopService.RejectOrder(id, body.Reason)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.reject"), err)
		return
	}
	if !rejected {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.reject"), service.ErrShopOrderNotPending)
		return
	}
	// The stored reason is read back rather than reused from the request, so the
	// buyer hears exactly what the order now records.
	if orderErr == nil && order.Status == model.ShopOrderPending {
		if stored, err := a.shopService.GetOrder(id); err == nil {
			tgbot.NotifyShopOrderRejected(stored)
		}
	}
	jsonMsg(c, I18nWeb(c, "pages.shop.toasts.reject"), nil)
}

// topups lists the wallet charge requests, newest first.
func (a *ShopController) topups(c *gin.Context) {
	topups, err := a.shopService.AllTopups(200)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.load"), err)
		return
	}
	jsonObj(c, topups, nil)
}

// approveTopup credits the wallet through the same code path the bot uses, then
// tells the buyer when the bot is running.
func (a *ShopController) approveTopup(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.topupApprove"), err)
		return
	}
	topup, balance, err := a.shopService.ApproveTopup(id)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.topupApprove"), err)
		return
	}
	tgbot.NotifyWalletTopupApproved(topup, balance)
	jsonMsgObj(c, I18nWeb(c, "pages.shop.toasts.topupApprove"), topup, nil)
}

func (a *ShopController) rejectTopup(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.topupReject"), err)
		return
	}
	topup, topupErr := a.shopService.GetTopup(id)
	rejected, err := a.shopService.RejectTopup(id)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.topupReject"), err)
		return
	}
	if !rejected {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.topupReject"), service.ErrShopTopupNotPending)
		return
	}
	if topupErr == nil && topup != nil {
		tgbot.NotifyWalletTopupRejected(topup)
	}
	jsonMsg(c, I18nWeb(c, "pages.shop.toasts.topupReject"), nil)
}

// discounts lists every coupon, newest first, for the panel's table.
func (a *ShopController) discounts(c *gin.Context) {
	discounts, err := a.shopService.Discounts()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.load"), err)
		return
	}
	jsonObj(c, discounts, nil)
}

// saveDiscount creates a coupon, or replaces the row an edit names.
func (a *ShopController) saveDiscount(c *gin.Context) {
	var body model.ShopDiscount
	if err := c.ShouldBindJSON(&body); err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.discountSave"), err)
		return
	}
	discount, err := a.shopService.SaveDiscount(body)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.discountSave"), err)
		return
	}
	jsonMsgObj(c, I18nWeb(c, "pages.shop.toasts.discountSave"), discount, nil)
}

func (a *ShopController) toggleDiscount(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.discountSave"), err)
		return
	}
	var body struct {
		Enable bool `json:"enable"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.discountSave"), err)
		return
	}
	if err := a.shopService.ToggleDiscount(id, body.Enable); err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.discountSave"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.shop.toasts.discountSave"), nil)
}

func (a *ShopController) deleteDiscount(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.discountDelete"), err)
		return
	}
	if err := a.shopService.DeleteDiscount(id); err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.discountDelete"), err)
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.shop.toasts.discountDelete"), nil)
}
