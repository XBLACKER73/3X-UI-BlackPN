package controller

import (
	"errors"
	"strconv"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service/panel"
	"github.com/mhsanaei/3x-ui/v3/internal/web/session"

	"github.com/gin-gonic/gin"
)

// UserController manages panel accounts: roles, section permissions and access state.
type UserController struct {
	BaseController
	userService  panel.UserService
	auditService service.AuditService
}

// UserView is the public account shape sent to the panel; hashes never leave the server.
type UserView struct {
	Id          int      `json:"id"`
	Username    string   `json:"username"`
	Role        string   `json:"role"`
	Permissions []string `json:"permissions"`
	Disabled    bool     `json:"disabled"`
	CreatedAt   int64    `json:"createdAt"`
}

func userView(u *model.User) UserView {
	role := model.NormalizeRole(u.Role)
	if role == "" {
		role = model.RoleSupport
	}
	return UserView{
		Id:          u.Id,
		Username:    u.Username,
		Role:        role,
		Permissions: u.EffectivePermissions(),
		Disabled:    u.Disabled,
		CreatedAt:   u.CreatedAt,
	}
}

func NewUserController(g *gin.RouterGroup) *UserController {
	a := &UserController{}
	a.initRouter(g)
	return a
}

func (a *UserController) initRouter(g *gin.RouterGroup) {
	g = g.Group("/users")
	g.GET("/me", a.me)
	g.GET("", a.list)
	g.POST("", a.create)
	g.POST("/:id/update", a.update)
	g.POST("/:id/delete", a.deleteUser)
}

// me tells the panel UI who is logged in and which sections they may open.
func (a *UserController) me(c *gin.Context) {
	user := session.GetLoginUser(c)
	if user == nil {
		pureJsonMsg(c, 401, false, "not logged in")
		return
	}
	view := userView(user)
	isOwner := user.IsOwner()
	jsonObj(c, gin.H{
		"id":          view.Id,
		"username":    view.Username,
		"role":        view.Role,
		"permissions": view.Permissions,
		"isOwner":     isOwner,
		"disabled":    view.Disabled,
	}, nil)
}

func (a *UserController) requireOwner(c *gin.Context) bool {
	user := session.GetLoginUser(c)
	if user == nil || !user.IsOwner() {
		pureJsonMsg(c, 403, false, "owner access required")
		return false
	}
	return true
}

func (a *UserController) list(c *gin.Context) {
	if !a.requireOwner(c) {
		return
	}
	users, err := a.userService.ListUsers()
	if err != nil {
		jsonMsg(c, "failed to load users", err)
		return
	}
	out := make([]UserView, 0, len(users))
	for _, u := range users {
		out = append(out, userView(u))
	}
	jsonObj(c, out, nil)
}

type userForm struct {
	Username    string   `json:"username"`
	Password    string   `json:"password"`
	Role        string   `json:"role"`
	Permissions []string `json:"permissions"`
	Disabled    bool     `json:"disabled"`
}

func (a *UserController) create(c *gin.Context) {
	if !a.requireOwner(c) {
		return
	}
	var form userForm
	if err := c.ShouldBindJSON(&form); err != nil {
		jsonMsg(c, "invalid form data", err)
		return
	}
	user, err := a.userService.CreateUser(form.Username, form.Password, form.Role, form.Permissions)
	if err != nil {
		jsonMsg(c, "failed to create user", err)
		return
	}
	jsonObj(c, userView(user), nil)
}

func (a *UserController) update(c *gin.Context) {
	if !a.requireOwner(c) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		jsonMsg(c, "invalid user id", errors.New("bad id"))
		return
	}
	var form userForm
	if err := c.ShouldBindJSON(&form); err != nil {
		jsonMsg(c, "invalid form data", err)
		return
	}
	user, err := a.userService.UpdateManagedUser(id, form.Username, form.Password, form.Role, form.Permissions, form.Disabled)
	if err != nil {
		jsonMsg(c, "failed to update user", err)
		return
	}
	jsonObj(c, userView(user), nil)
}

func (a *UserController) deleteUser(c *gin.Context) {
	if !a.requireOwner(c) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		jsonMsg(c, "invalid user id", errors.New("bad id"))
		return
	}
	me := session.GetLoginUser(c)
	if me != nil && me.Id == id {
		jsonMsg(c, "you can not delete your own account", errors.New("self delete refused"))
		return
	}
	if err := a.userService.DeleteUser(id); err != nil {
		jsonMsg(c, "failed to delete user", err)
		return
	}
	jsonMsg(c, "user deleted", nil)
}
