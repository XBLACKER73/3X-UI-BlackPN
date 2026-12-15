package panel

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/util/crypto"
	ldaputil "github.com/mhsanaei/3x-ui/v3/internal/util/ldap"
	"github.com/mhsanaei/3x-ui/v3/internal/util/totp"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// UserService provides business logic for user management and authentication.
// It handles user creation, login, password management, and 2FA operations.
type UserService struct {
	settingService service.SettingService
}

// GetFirstUser retrieves the first user from the database.
// This is typically used for initial setup or when there's only one admin user.
func (s *UserService) GetFirstUser() (*model.User, error) {
	db := database.GetDB()

	user := &model.User{}
	err := db.Model(model.User{}).
		First(user).
		Error
	if err != nil {
		return nil, err
	}
	return user, nil
}

// HasDefaultCredential reports that nobody has chosen the login yet: a database
// holds no user before the first start, and an older one may still hold admin/admin.
func (s *UserService) HasDefaultCredential() (bool, error) {
	user, err := s.GetFirstUser()
	if database.IsNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return user.Username == "admin" && crypto.CheckPasswordHash(user.Password, "admin"), nil
}

func (s *UserService) CheckUser(username string, password string, twoFactorCode string) (*model.User, error) {
	db := database.GetDB()

	user := &model.User{}

	err := db.Model(model.User{}).
		Where("username = ?", username).
		First(user).
		Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, errors.New("invalid credentials")
	} else if err != nil {
		logger.Warning("check user err:", err)
		return nil, err
	}

	if user.Disabled {
		return nil, errors.New("account disabled")
	}

	if !crypto.CheckPasswordHash(user.Password, password) {
		ldapEnabled, _ := s.settingService.GetLdapEnable()
		if !ldapEnabled {
			return nil, errors.New("invalid credentials")
		}

		host, _ := s.settingService.GetLdapHost()
		port, _ := s.settingService.GetLdapPort()
		useTLS, _ := s.settingService.GetLdapUseTLS()
		skipVerify, _ := s.settingService.GetLdapInsecureSkipVerify()
		bindDN, _ := s.settingService.GetLdapBindDN()
		ldapPass, _ := s.settingService.GetLdapPassword()
		baseDN, _ := s.settingService.GetLdapBaseDN()
		userFilter, _ := s.settingService.GetLdapUserFilter()
		userAttr, _ := s.settingService.GetLdapUserAttr()

		cfg := ldaputil.Config{
			Host:               host,
			Port:               port,
			UseTLS:             useTLS,
			InsecureSkipVerify: skipVerify,
			BindDN:             bindDN,
			Password:           ldapPass,
			BaseDN:             baseDN,
			UserFilter:         userFilter,
			UserAttr:           userAttr,
		}
		ok, err := ldaputil.AuthenticateUser(cfg, username, password)
		if err != nil || !ok {
			return nil, errors.New("invalid credentials")
		}
	}

	twoFactorEnable, err := s.settingService.GetTwoFactorEnable()
	if err != nil {
		logger.Warning("check two factor err:", err)
		return nil, err
	}

	if twoFactorEnable {
		twoFactorToken, err := s.settingService.GetTwoFactorToken()
		if err != nil {
			logger.Warning("check two factor token err:", err)
			return nil, err
		}

		if !totp.VerifyWithSkew(twoFactorToken, twoFactorCode, time.Now()) {
			return nil, errors.New("invalid 2fa code")
		}
	}

	return user, nil
}

func (s *UserService) BumpLoginEpoch() error {
	db := database.GetDB()
	return db.Model(model.User{}).
		Where("1 = 1").
		Update("login_epoch", gorm.Expr("login_epoch + 1")).
		Error
}

func (s *UserService) UpdateUser(id int, username string, password string) error {
	if len(username) > MaxUsernameLength {
		return fmt.Errorf("username can not be longer than %d bytes", MaxUsernameLength)
	}
	db := database.GetDB()
	hashedPassword, err := crypto.HashPasswordAsBcrypt(password)
	if err != nil {
		return err
	}

	twoFactorEnable, err := s.settingService.GetTwoFactorEnable()
	if err != nil {
		return err
	}

	if twoFactorEnable {
		_ = s.settingService.SetTwoFactorEnable(false)
		_ = s.settingService.SetTwoFactorToken("")
	}

	return db.Model(model.User{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"username":    username,
			"password":    hashedPassword,
			"login_epoch": gorm.Expr("login_epoch + 1"),
		}).
		Error
}

func (s *UserService) UpdateFirstUser(username string, password string) error {
	if username == "" {
		return errors.New("username can not be empty")
	} else if len(username) > MaxUsernameLength {
		return fmt.Errorf("username can not be longer than %d bytes", MaxUsernameLength)
	} else if password == "" {
		return errors.New("password can not be empty")
	}
	hashedPassword, er := crypto.HashPasswordAsBcrypt(password)

	if er != nil {
		return er
	}

	db := database.GetDB()
	user := &model.User{}
	err := db.Model(model.User{}).First(user).Error
	if database.IsNotFound(err) {
		user.Username = username
		user.Password = hashedPassword
		return db.Model(model.User{}).Create(user).Error
	} else if err != nil {
		return err
	}
	user.Username = username
	user.Password = hashedPassword
	user.LoginEpoch++
	return db.Save(user).Error
}

// MaxUsernameLength bounds a panel username: the login route refuses longer names before
// logging or recording them, so no stored name may exceed it.
const MaxUsernameLength = 256

// GetUserByID loads one panel user row.
func (s *UserService) GetUserByID(id int) (*model.User, error) {
	db := database.GetDB()
	user := &model.User{}
	if err := db.Model(model.User{}).Where("id = ?", id).First(user).Error; err != nil {
		return nil, err
	}
	return user, nil
}

// ListUsers returns every panel account ordered by id, never exposing hashes to callers
// that only need the public fields (Password has json:"-").
func (s *UserService) ListUsers() ([]*model.User, error) {
	db := database.GetDB()
	var users []*model.User
	if err := db.Model(&model.User{}).Order("id asc").Find(&users).Error; err != nil {
		return nil, err
	}
	return users, nil
}

// CountOwners counts enabled accounts holding the owner role (including legacy rows
// whose role column is still empty).
func (s *UserService) CountOwners() (int64, error) {
	db := database.GetDB()
	var count int64
	err := db.Model(&model.User{}).
		Where("(role = ? OR role = ? OR role IS NULL) AND disabled = ?", "", model.RoleOwner, false).
		Count(&count).Error
	return count, err
}

func validateManagedUser(username, password string) error {
	if strings.TrimSpace(username) == "" {
		return errors.New("username can not be empty")
	}
	if strings.ContainsAny(username, " \t\r\n") {
		return errors.New("username can not contain spaces")
	}
	if len(username) > MaxUsernameLength {
		return fmt.Errorf("username can not be longer than %d bytes", MaxUsernameLength)
	}
	if password == "" {
		return errors.New("password can not be empty")
	}
	return nil
}

// CreateUser adds a new panel account with a role and optional explicit permissions.
func (s *UserService) CreateUser(username, password, role string, permissions []string) (*model.User, error) {
	username = strings.TrimSpace(username)
	if err := validateManagedUser(username, password); err != nil {
		return nil, err
	}
	role = model.NormalizeRole(role)
	if role == "" {
		return nil, errors.New("unknown role")
	}
	db := database.GetDB()
	var existing int64
	if err := db.Model(&model.User{}).Where("username = ?", username).Count(&existing).Error; err != nil {
		return nil, err
	}
	if existing > 0 {
		return nil, errors.New("username already exists")
	}
	hashed, err := crypto.HashPasswordAsBcrypt(password)
	if err != nil {
		return nil, err
	}
	user := &model.User{
		Username:    username,
		Password:    hashed,
		Role:        role,
		Permissions: model.EncodePermissions(permissions),
		CreatedAt:   time.Now().UnixMilli(),
	}
	if user.IsOwner() {
		user.Permissions = ""
	}
	if err := db.Create(user).Error; err != nil {
		return nil, err
	}
	return user, nil
}

// UpdateManagedUser edits an account's credentials, role, permissions or enabled state.
// Password is optional: an empty value keeps the stored hash. The last enabled owner can
// neither be demoted nor disabled.
func (s *UserService) UpdateManagedUser(id int, username, password, role string, permissions []string, disabled bool) (*model.User, error) {
	username = strings.TrimSpace(username)
	if username == "" {
		return nil, errors.New("username can not be empty")
	}
	if strings.ContainsAny(username, " \t\r\n") {
		return nil, errors.New("username can not contain spaces")
	}
	if len(username) > MaxUsernameLength {
		return nil, fmt.Errorf("username can not be longer than %d bytes", MaxUsernameLength)
	}
	role = model.NormalizeRole(role)
	if role == "" {
		return nil, errors.New("unknown role")
	}
	db := database.GetDB()
	current := &model.User{}
	if err := db.Model(&model.User{}).Where("id = ?", id).First(current).Error; err != nil {
		return nil, err
	}
	var conflicts int64
	if err := db.Model(&model.User{}).Where("username = ? AND id <> ?", username, id).Count(&conflicts).Error; err != nil {
		return nil, err
	}
	if conflicts > 0 {
		return nil, errors.New("username already exists")
	}
	wasOwner := current.IsOwner() && !current.Disabled
	willBeOwner := role == model.RoleOwner && !disabled
	if wasOwner && !willBeOwner {
		owners, err := s.CountOwners()
		if err != nil {
			return nil, err
		}
		if owners <= 1 {
			return nil, errors.New("at least one enabled owner account must remain")
		}
	}
	updates := map[string]any{
		"username":    username,
		"role":        role,
		"permissions": model.EncodePermissions(permissions),
		"disabled":    disabled,
		"login_epoch": gorm.Expr("login_epoch + 1"),
	}
	if role == model.RoleOwner {
		updates["permissions"] = ""
	}
	if password != "" {
		hashed, err := crypto.HashPasswordAsBcrypt(password)
		if err != nil {
			return nil, err
		}
		updates["password"] = hashed
	}
	if err := db.Model(&model.User{}).Where("id = ?", id).Updates(updates).Error; err != nil {
		return nil, err
	}
	return s.GetUserByID(id)
}

// DeleteUser removes one panel account. The last enabled owner can not be deleted.
func (s *UserService) DeleteUser(id int) error {
	db := database.GetDB()
	current := &model.User{}
	if err := db.Model(&model.User{}).Where("id = ?", id).First(current).Error; err != nil {
		return err
	}
	if current.IsOwner() && !current.Disabled {
		owners, err := s.CountOwners()
		if err != nil {
			return err
		}
		if owners <= 1 {
			return errors.New("at least one enabled owner account must remain")
		}
	}
	return db.Where("id = ?", id).Delete(&model.User{}).Error
}
