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
	g.GET("/orders", a.orders)
	g.POST("/orders/:id/approve", a.approve)
	g.POST("/orders/:id/reject", a.reject)
}

func (a *ShopController) getConfig(c *gin.Context) {
	cfg, err := a.shopService.GetConfig()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.load"), err)
		return
	}
	jsonObj(c, cfg, nil)
}

func (a *ShopController) saveConfig(c *gin.Context) {
	// The payload is the shop's own settings type: the panel edits the same
	// fields the bot reads, so no second shape can drift from it.
	var body service.ShopConfig
	if err := c.ShouldBindJSON(&body); err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.save"), err)
		return
	}
	if body.Plans == nil {
		body.Plans = []service.ShopPlan{}
	}
	cfg := body
	if err := a.shopService.SaveConfig(&cfg); err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.save"), err)
		return
	}
	jsonMsgObj(c, I18nWeb(c, "pages.shop.toasts.save"), cfg, nil)
}

func (a *ShopController) orders(c *gin.Context) {
	orders, err := a.shopService.AllOrders(200)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.load"), err)
		return
	}
	jsonObj(c, orders, nil)
}

// approve delivers an order from the panel through the same code path as the
// bot, then sends the buyer the links when the bot is running.
func (a *ShopController) approve(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.approve"), err)
		return
	}
	order, err := a.shopService.ApproveOrder(id)
	if err != nil {
		if errors.Is(err, service.ErrShopNodePending) {
			err = errors.New(I18nWeb(c, "pages.shop.nodePending"))
		}
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.approve"), err)
		return
	}
	tgbot.NotifyShopOrderDelivered(order)
	jsonMsgObj(c, I18nWeb(c, "pages.shop.toasts.approve"), order, nil)
}

func (a *ShopController) reject(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.reject"), err)
		return
	}
	order, orderErr := a.shopService.GetOrder(id)
	rejected, err := a.shopService.RejectOrder(id)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.reject"), err)
		return
	}
	if !rejected {
		jsonMsg(c, I18nWeb(c, "pages.shop.toasts.reject"), service.ErrShopOrderNotPending)
		return
	}
	if orderErr == nil && order.Status == model.ShopOrderPending {
		tgbot.NotifyShopOrderRejected(order)
	}
	jsonMsg(c, I18nWeb(c, "pages.shop.toasts.reject"), nil)
}
