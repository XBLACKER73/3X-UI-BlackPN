package controller

import (
	"errors"
	"strconv"

	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
	"github.com/mhsanaei/3x-ui/v3/internal/web/session"

	"github.com/gin-gonic/gin"
)

// TicketsController exposes customer support threads to panel staff.
type TicketsController struct {
	BaseController
	supportService service.SupportService
}

func NewTicketsController(g *gin.RouterGroup) *TicketsController {
	a := &TicketsController{}
	a.initRouter(g)
	return a
}

func (a *TicketsController) initRouter(g *gin.RouterGroup) {
	g = g.Group("/tickets")
	g.GET("", a.list)
	g.GET("/:id", a.get)
	g.POST("/:id/reply", a.reply)
	g.POST("/:id/status", a.setStatus)
	g.POST("/:id/delete", a.deleteTicket)
}

func (a *TicketsController) list(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "100"))
	rows, err := a.supportService.ListTickets(c.Query("status"), c.Query("department"), limit)
	if err != nil {
		jsonMsg(c, "failed to load tickets", err)
		return
	}
	jsonObj(c, rows, nil)
}

func (a *TicketsController) get(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		jsonMsg(c, "invalid ticket id", errors.New("bad id"))
		return
	}
	ticket, err := a.supportService.GetTicket(id)
	if err != nil {
		jsonMsg(c, "failed to load ticket", err)
		return
	}
	messages, err := a.supportService.TicketMessages(id)
	if err != nil {
		jsonMsg(c, "failed to load ticket messages", err)
		return
	}
	jsonObj(c, gin.H{"ticket": ticket, "messages": messages}, nil)
}

type ticketReplyForm struct {
	Body string `json:"body"`
}

func (a *TicketsController) reply(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		jsonMsg(c, "invalid ticket id", errors.New("bad id"))
		return
	}
	var form ticketReplyForm
	if err := c.ShouldBindJSON(&form); err != nil {
		jsonMsg(c, "invalid form data", err)
		return
	}
	author := "panel"
	if user := session.GetLoginUser(c); user != nil {
		author = user.Username
	}
	ticket, message, err := a.supportService.AddTicketMessage(id, true, author, form.Body)
	if err != nil {
		jsonMsg(c, "failed to send reply", err)
		return
	}
	jsonObj(c, gin.H{"ticket": ticket, "message": message}, nil)
}

type ticketStatusForm struct {
	Status string `json:"status"`
}

func (a *TicketsController) setStatus(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		jsonMsg(c, "invalid ticket id", errors.New("bad id"))
		return
	}
	var form ticketStatusForm
	if err := c.ShouldBindJSON(&form); err != nil {
		jsonMsg(c, "invalid form data", err)
		return
	}
	if err := a.supportService.SetTicketStatus(id, form.Status); err != nil {
		jsonMsg(c, "failed to update ticket", err)
		return
	}
	jsonMsg(c, "ticket updated", nil)
}

func (a *TicketsController) deleteTicket(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		jsonMsg(c, "invalid ticket id", errors.New("bad id"))
		return
	}
	if err := a.supportService.DeleteTicket(id); err != nil {
		jsonMsg(c, "failed to delete ticket", err)
		return
	}
	jsonMsg(c, "ticket deleted", nil)
}
