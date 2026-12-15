package controller

import (
	"net/http"
	"strings"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/util/wirecodec"
	"github.com/mhsanaei/3x-ui/v3/internal/web/mcp"
	"github.com/mhsanaei/3x-ui/v3/internal/web/middleware"
	"github.com/mhsanaei/3x-ui/v3/internal/web/runtime"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service/panel"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service/tgbot"
	"github.com/mhsanaei/3x-ui/v3/internal/web/session"

	"github.com/gin-gonic/gin"
)

// APIController handles the main API routes for the BPN panel, including inbounds and server management.
type APIController struct {
	BaseController
	inboundController     *InboundController
	serverController      *ServerController
	nodeController        *NodeController
	hostController        *HostController
	settingController     *SettingController
	xraySettingController *XraySettingController
	userService           panel.UserService
	settingService        service.SettingService
	apiTokenService       panel.ApiTokenService
	Tgbot                 tgbot.Tgbot
}

// NewAPIController creates a new APIController instance and initializes its routes.
// router is the full engine; MCP tool calls re-enter it as ordinary API requests.
func NewAPIController(g *gin.RouterGroup, router http.Handler) *APIController {
	a := &APIController{}
	a.initRouter(g, router)
	return a
}

func (a *APIController) LastStatus() *service.Status {
	return a.serverController.serverService.LastStatus()
}

// requireMCPEnabled hides the MCP endpoint until the operator turns it on: it hands
// a token's whole API reach to whatever agent holds that token.
func (a *APIController) requireMCPEnabled(c *gin.Context) {
	if enabled, err := a.settingService.GetMcpEnable(); err != nil || !enabled {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	c.Next()
}

func (a *APIController) checkAPIAuth(c *gin.Context) {
	setAuthenticated := func(scope string) {
		if u, err := a.userService.GetFirstUser(); err == nil {
			session.SetAPIAuthUser(c, u)
		}
		c.Set("api_authed", true)
		c.Set("api_token_scope", scope)
	}
	matchedScope := ""
	if after, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer "); ok {
		if row, matched := a.apiTokenService.MatchToken(after); matched {
			matchedScope = row.Scope
			if isMovePeerScope(row.Scope) && strings.Contains(c.FullPath(), runtime.InboundMovePeerPath+"/") {
				c.Set(inboundMoveCredentialKey, moveBearerFingerprint(after))
			}
		}
	}
	// Verified mTLS keeps its historical node-sync identity. Only an explicit
	// node-admin bearer elevates it to panel-administration authority.
	if c.Request.TLS != nil && len(c.Request.TLS.VerifiedChains) > 0 {
		scope := model.ApiScopeNodeSync
		if matchedScope == model.ApiScopeNodeAdmin {
			scope = model.ApiScopeNodeAdmin
		}
		setAuthenticated(scope)
		c.Next()
		return
	}
	if matchedScope != "" {
		setAuthenticated(matchedScope)
		c.Next()
		return
	}
	if !session.IsLogin(c) {
		// A presented Bearer token is not an anonymous scan: return 401 so
		// callers can distinguish a bad/disabled token from a wrong base path
		// (NoRoute still 404s). XHR keeps 401; bare unauthenticated stays 404.
		authHdr := c.GetHeader("Authorization")
		if strings.HasPrefix(authHdr, "Bearer ") || c.GetHeader("X-Requested-With") == "XMLHttpRequest" {
			c.AbortWithStatus(http.StatusUnauthorized)
		} else {
			c.AbortWithStatus(http.StatusNotFound)
		}
		return
	}
	c.Next()
}

// monitorScopeAllow exposes only status/metrics routes without sensitive data.
// Keys are route patterns relative to /panel/api.
var monitorScopeAllow = map[string]struct{}{
	"/server/status":                              {},
	"/server/cpuHistory/:bucket":                  {},
	"/server/history/:metric/:bucket":             {},
	"/server/overviewHistory/:bucket":             {},
	"/server/xrayMetricsState":                    {},
	"/server/xrayMetricsHistory/:metric/:bucket":  {},
	"/server/xrayObservatory":                     {},
	"/server/xrayObservatoryHistory/:tag/:bucket": {},
	"/server/getXrayVersion":                      {},
	"/server/getPanelUpdateInfo":                  {},
	"/nodes/history/:id/:metric/:bucket":          {},
}

// nodeSyncScopeAllow is the node-sync route/method allowlist relative to
// /panel/api; Gin patterns prevent concrete parameters broadening authority.
var nodeSyncScopeAllow = map[string]map[string]struct{}{
	"/server/status":               {http.MethodGet: {}},
	"/inbounds/list":               {http.MethodGet: {}},
	"/inbounds/catalog":            {http.MethodGet: {}},
	"/inbounds/trafficSnapshot":    {http.MethodGet: {}},
	"/inbounds/add":                {http.MethodPost: {}},
	"/inbounds/del/:id":            {http.MethodPost: {}},
	"/inbounds/update/:id":         {http.MethodPost: {}},
	"/inbounds/:id/guardedRemark":  {http.MethodPost: {}},
	"/inbounds/:id/subSortIndex":   {http.MethodPost: {}},
	"/clients/add":                 {http.MethodPost: {}},
	"/clients/del/:email":          {http.MethodPost: {}},
	"/clients/del":                 {http.MethodPost: {}, http.MethodDelete: {}},
	"/clients/retireReplica":       {http.MethodPost: {}},
	"/clients/:email/detach":       {http.MethodPost: {}},
	"/clients/update/:email":       {http.MethodPost: {}},
	"/clients/update":              {http.MethodPost: {}},
	"/server/dropDepletedSessions": {http.MethodPost: {}},
	"/server/restartXrayService":   {http.MethodPost: {}},
	"/server/getWebCertFiles":      {http.MethodGet: {}},
	"/server/descendants":          {http.MethodGet: {}},
	"/clients/resetTraffic/:email": {http.MethodPost: {}},
	"/clients/bulkResetTraffic":    {http.MethodPost: {}},
	"/inbounds/resetAllTraffics":   {http.MethodPost: {}},
	"/inbounds/:id/resetTraffic":   {http.MethodPost: {}},
	"/clients/onlinesByGuid":       {http.MethodPost: {}},
	"/clients/onlines":             {http.MethodPost: {}},
	"/clients/lastOnline":          {http.MethodPost: {}},
	"/clients/activeInbounds":      {http.MethodPost: {}},
	"/inbounds/pushClientTraffics": {http.MethodPost: {}},
	"/server/clientIps":            {http.MethodGet: {}, http.MethodPost: {}},
	"/clients/clientIpsByGuid":     {http.MethodPost: {}},
	"/hosts/list":                  {http.MethodGet: {}},
}

var nodeAdminScopeAllow = map[string]map[string]struct{}{
	"/inbounds/summary":     {http.MethodGet: {}},
	"/server/updatePanel":   {http.MethodPost: {}},
	"/setting/restartPanel": {http.MethodPost: {}},
}

func scopeAllows(allow map[string]map[string]struct{}, path, method string) bool {
	methods, exists := allow[path]
	if !exists {
		return false
	}
	_, exists = methods[method]
	return exists
}

// enforceTokenScope applies explicit allowlists to restricted API tokens.
// Admin tokens and session-login users retain their existing behavior.
func (a *APIController) enforceTokenScope(c *gin.Context) {
	scopeVal, ok := c.Get("api_token_scope")
	if !ok {
		c.Next()
		return
	}
	scope, _ := scopeVal.(string)
	if scope == model.ApiScopeAdmin {
		c.Next()
		return
	}
	deny := func() {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
			"success": false,
			"msg":     "this API token is not permitted to access this endpoint",
		})
	}
	rel := relAPIPath(c.FullPath())
	bindingProbe := rel == "/clients/get" && c.Request.Method == http.MethodGet &&
		c.Request.URL.Query().Has("deleteBinding") && c.GetHeader(wirecodec.MasterPushHeader) == "1"
	switch scope {
	case model.ApiScopeMonitor:
		if _, allowed := monitorScopeAllow[rel]; allowed && (c.Request.Method == http.MethodGet || c.Request.Method == http.MethodHead) {
			c.Next()
			return
		}
	case model.ApiScopeNodeSync:
		if bindingProbe || scopeAllows(nodeSyncScopeAllow, rel, c.Request.Method) {
			c.Next()
			return
		}
	case model.ApiScopeNodeAdmin:
		if bindingProbe || scopeAllows(nodeSyncScopeAllow, rel, c.Request.Method) || scopeAllows(nodeAdminScopeAllow, rel, c.Request.Method) {
			c.Next()
			return
		}
	default:
		deny()
		return
	}
	deny()
}

// enforceUserAccess applies section-level permissions to session-login users.
// Restricted API tokens and mTLS callers keep their own allowlists, so only
// requests without api_token_scope are checked here.
func (a *APIController) enforceUserAccess(c *gin.Context) {
	if _, token := c.Get("api_token_scope"); token {
		c.Next()
		return
	}
	user := session.GetLoginUser(c)
	if user == nil {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "msg": "not logged in"})
		return
	}
	if user.IsOwner() {
		c.Next()
		return
	}
	rel := relAPIPath(c.FullPath())
	section := panelSectionForPath(rel)
	if section == "" {
		c.Next()
		return
	}
	if !user.HasPermission(section) {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
			"success": false,
			"msg":     "your account does not have access to this section",
		})
		return
	}
	c.Next()
}

// panelSectionForPath maps an API route relative to /panel/api to its permission
// section. An empty result is open to every signed-in user.
func panelSectionForPath(rel string) string {
	switch {
	case rel == "/openapi.json":
		return ""
	case strings.HasPrefix(rel, "/users"):
		return model.PermUsers
	case strings.HasPrefix(rel, "/audit"):
		return model.PermAudit
	case strings.HasPrefix(rel, "/tickets"):
		return model.PermTickets
	case strings.HasPrefix(rel, "/tunnel"):
		return model.PermSettings
	case strings.HasPrefix(rel, "/inbounds"), strings.HasPrefix(rel, "/realityWatch"):
		return model.PermInbounds
	case strings.HasPrefix(rel, "/clients"):
		return model.PermClients
	case strings.HasPrefix(rel, "/shop"):
		return model.PermShop
	case strings.HasPrefix(rel, "/nodes"):
		return model.PermNodes
	case strings.HasPrefix(rel, "/hosts"):
		return model.PermHosts
	case strings.HasPrefix(rel, "/xray"), strings.HasPrefix(rel, "/sub-balancers"):
		return model.PermXray
	case strings.HasPrefix(rel, "/setting"):
		// Every page needs the settings snapshot and its own profile form.
		if rel == "/setting/all" || rel == "/setting/updateUser" || rel == "/setting/getDefaultJsonConfig" {
			return ""
		}
		return model.PermSettings
	case strings.HasPrefix(rel, "/server"):
		if strings.HasPrefix(rel, "/server/clientIps") {
			return model.PermClients
		}
		if strings.HasPrefix(rel, "/server/descendants") {
			return model.PermNodes
		}
		for _, safe := range []string{
			"/server/status", "/server/cpuHistory/", "/server/history/",
			"/server/overviewHistory/", "/server/xrayMetrics", "/server/xrayObservatory",
			"/server/getXrayVersion", "/server/getPanelUpdateInfo", "/server/getUpdateStatus",
		} {
			if strings.HasPrefix(rel, safe) {
				return model.PermDashboard
			}
		}
		return model.PermSettings
	default:
		// Anything not mapped above needs settings access, so a new route is
		// never silently exposed to a limited role.
		return model.PermSettings
	}
}

// auditMutations records every successful state-changing API request.
func (a *APIController) auditMutations(c *gin.Context) {
	method := c.Request.Method
	if method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions {
		c.Next()
		return
	}
	c.Next()
	status := c.Writer.Status()
	if status < 200 || status >= 400 {
		return
	}
	entry := model.AuditLog{
		Method: method,
		Path:   c.Request.URL.Path,
		Status: status,
		IP:     getRemoteIp(c),
	}
	if scope, ok := c.Get("api_token_scope"); ok {
		entry.Username = "api-token"
		if s, _ := scope.(string); s != "" {
			entry.Username = "api-token:" + s
		}
	} else if user := session.GetLoginUser(c); user != nil {
		entry.UserId = user.Id
		entry.Username = user.Username
	} else {
		return
	}
	auditSvc := service.AuditService{}
	auditSvc.Record(entry)
}

func relAPIPath(fullPath string) string {
	const marker = "/panel/api"
	_, after, ok := strings.Cut(fullPath, marker)
	if !ok {
		return ""
	}
	return after
}

// initRouter sets up the API routes for inbounds, server, and other endpoints.
func (a *APIController) initRouter(g *gin.RouterGroup, router http.Handler) {
	a.registerInboundMovePeerRoutes(g)
	// Main API group
	api := g.Group("/panel/api")
	api.Use(a.checkAPIAuth)
	api.Use(a.enforceTokenScope)
	api.Use(a.enforceUserAccess)
	api.Use(a.auditMutations)
	// Decode + verify the node config envelope (zstd + X-Config-Sha256) and
	// advertise support, before CSRF/handlers read the body.
	api.Use(middleware.ConfigEnvelopeMiddleware())
	api.Use(middleware.CSRFMiddleware(getRemoteIp))

	api.GET("/openapi.json", ServeOpenAPISpec)

	// Inbounds API
	inbounds := api.Group("/inbounds")
	a.inboundController = NewInboundController(inbounds)

	clients := api.Group("/clients")
	NewClientController(clients)
	NewGroupController(clients)

	// Server API
	server := api.Group("/server")
	a.serverController = NewServerController(server)

	// Nodes API — multi-panel management
	nodes := api.Group("/nodes")
	a.nodeController = NewNodeController(nodes)
	a.nodeController.localStatus = a.LastStatus

	// Hosts API — per-inbound override endpoints for subscription links
	hosts := api.Group("/hosts")
	a.hostController = NewHostController(hosts)

	// Shop API — the Telegram shop's settings, plans and pending orders.
	NewShopController(api.Group("/shop"))

	// Settings + Xray config management live under the API surface too, so the
	// same API token drives them. Paths are /panel/api/setting/* and
	// /panel/api/xray/*.
	a.settingController = NewSettingController(api)
	a.xraySettingController = NewXraySettingController(api)

	// Panel users, roles and section permissions.
	NewUserController(api)

	// Administrator audit trail.
	NewAuditController(api)

	// Customer support tickets and their reply threads.
	NewTicketsController(api)

	// Reverse tunnel (Overal-Tun) management: panel = Kharej, remote = Iran.
	NewTunnelController(api)

	// Subscription balancers — client-side balancers for the JSON sub output
	NewSubBalancerController(api)

	// REALITY watch — spare targets and automatic replacement per REALITY inbound
	NewRealityWatchController(api.Group("/realityWatch"))

	// Extra routes
	api.POST("/backuptotgbot", a.BackuptoTgbot)
	mcpHandler := gin.WrapH(mcp.NewHandler(router))
	api.POST(mcp.Path, a.requireMCPEnabled, mcpHandler)
	// Clients probe GET for an event stream; the handler's 405 is the spec's "none here".
	api.GET(mcp.Path, a.requireMCPEnabled, mcpHandler)
}

// BackuptoTgbot sends a backup of the panel data to Telegram bot admins.
func (a *APIController) BackuptoTgbot(c *gin.Context) {
	a.Tgbot.SendBackupToAdmins()
}
