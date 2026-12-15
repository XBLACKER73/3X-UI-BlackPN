package controller

import (
	"strconv"

	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
	"github.com/mhsanaei/3x-ui/v3/internal/web/session"

	"github.com/gin-gonic/gin"
)

// AuditController reads the administrator audit trail.
type AuditController struct {
	BaseController
	auditService service.AuditService
}

func NewAuditController(g *gin.RouterGroup) *AuditController {
	a := &AuditController{}
	a.initRouter(g)
	return a
}

func (a *AuditController) initRouter(g *gin.RouterGroup) {
	g = g.Group("/audit")
	g.GET("", a.list)
	g.POST("/clear", a.clear)
}

func (a *AuditController) list(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "100"))
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))
	rows, total, err := a.auditService.List(limit, offset, c.Query("q"))
	if err != nil {
		jsonMsg(c, "failed to load audit logs", err)
		return
	}
	jsonObj(c, gin.H{"items": rows, "total": total}, nil)
}

func (a *AuditController) clear(c *gin.Context) {
	user := session.GetLoginUser(c)
	if user == nil || !user.IsOwner() {
		pureJsonMsg(c, 403, false, "owner access required")
		return
	}
	if err := a.auditService.Clear(); err != nil {
		jsonMsg(c, "failed to clear audit logs", err)
		return
	}
	jsonMsg(c, "audit logs cleared", nil)
}
