package controller

import (
	"github.com/mhsanaei/3x-ui/v3/internal/web/service/overtunnel"

	"github.com/gin-gonic/gin"
)

// TunnelController exposes Overal-Tun reverse-tunnel management to the panel.
// The panel host is the Kharej side; Iran is configured over SSH.
type TunnelController struct {
	BaseController
	service *overtunnel.Service
}

func NewTunnelController(g *gin.RouterGroup) *TunnelController {
	a := &TunnelController{service: overtunnel.NewService()}
	a.initRouter(g)
	return a
}

func (a *TunnelController) initRouter(g *gin.RouterGroup) {
	tunnel := g.Group("/tunnel")
	tunnel.GET("/status", a.status)
	tunnel.GET("/list", a.list)
	tunnel.GET("/metrics", a.metrics)
	tunnel.POST("/install", a.install)
	tunnel.POST("/test-ssh", a.testSSH)
	tunnel.POST("/deploy", a.deploy)
	tunnel.POST("/monitor/connect", a.connectMonitoring)
	tunnel.GET("/job/:id", a.job)
	tunnel.POST("/action", a.action)
}

func (a *TunnelController) connectMonitoring(c *gin.Context) {
	var form overtunnel.ConnectMonitoringRequest
	if err := c.ShouldBindJSON(&form); err != nil {
		jsonMsg(c, "invalid form data", err)
		return
	}
	result, err := a.service.ConnectMonitoring(c.Request.Context(), form)
	if err != nil {
		jsonMsg(c, "monitoring setup failed", err)
		return
	}
	jsonObj(c, result, nil)
}

func (a *TunnelController) status(c *gin.Context) {
	jsonObj(c, a.service.Status(), nil)
}

func (a *TunnelController) list(c *gin.Context) {
	rows, err := a.service.List(c.Request.Context())
	if err != nil {
		jsonMsg(c, "failed to list tunnels", err)
		return
	}
	jsonObj(c, rows, nil)
}

func (a *TunnelController) metrics(c *gin.Context) {
	jsonObj(c, a.service.Metrics(c.Request.Context()), nil)
}

func (a *TunnelController) install(c *gin.Context) {
	if err := a.service.Install(c.Request.Context()); err != nil {
		jsonMsg(c, "failed to install the tunnel engine", err)
		return
	}
	jsonMsg(c, "tunnel engine installed", nil)
}

func (a *TunnelController) testSSH(c *gin.Context) {
	var form overtunnel.TestSSHRequest
	if err := c.ShouldBindJSON(&form); err != nil {
		jsonMsg(c, "invalid form data", err)
		return
	}
	result, err := a.service.TestSSH(c.Request.Context(), form)
	if err != nil {
		jsonMsg(c, "SSH connection test failed", err)
		return
	}
	jsonObj(c, result, nil)
}

func (a *TunnelController) deploy(c *gin.Context) {
	var form overtunnel.DeployRequest
	if err := c.ShouldBindJSON(&form); err != nil {
		jsonMsg(c, "invalid form data", err)
		return
	}
	job, err := a.service.Deploy(c.Request.Context(), form)
	if err != nil {
		jsonMsg(c, "failed to start tunnel deployment", err)
		return
	}
	jsonObj(c, job, nil)
}

func (a *TunnelController) job(c *gin.Context) {
	job, err := a.service.Job(c.Param("id"))
	if err != nil {
		jsonMsg(c, "failed to load tunnel job", err)
		return
	}
	jsonObj(c, job, nil)
}

func (a *TunnelController) action(c *gin.Context) {
	var form overtunnel.ActionRequest
	if err := c.ShouldBindJSON(&form); err != nil {
		jsonMsg(c, "invalid form data", err)
		return
	}
	result, err := a.service.Action(c.Request.Context(), form)
	if err != nil {
		jsonMsg(c, "tunnel action failed", err)
		return
	}
	jsonObj(c, result, nil)
}
