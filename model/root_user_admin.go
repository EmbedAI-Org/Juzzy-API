package model

import (
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

var (
	ErrRootUserNotFound      = errors.New("user not found")
	ErrCannotDisableRootUser = errors.New("cannot disable super administrator user")
	ErrLastTenantOwner       = errors.New("cannot disable the last owner of an enabled tenant")
	ErrRootPasswordInvalid   = errors.New("invalid password")
)

type RootUserListFilter struct {
	TenantID int64
	Tenant   string
	Keyword  string
	Status   *int
	Page     int
	PageSize int
}

type RootUserListItem struct {
	Id             int    `json:"id"`
	Username       string `json:"username"`
	DisplayName    string `json:"display_name"`
	Email          string `json:"email"`
	Role           int    `json:"role"`
	Status         int    `json:"status"`
	Quota          int64  `json:"quota"`
	Group          string `json:"group"`
	TenantId       int64  `json:"tenant_id"`
	TenantCode     string `json:"tenant_code"`
	TenantName     string `json:"tenant_name"`
	TenantType     string `json:"tenant_type"`
	TenantIdentity string `json:"tenant_identity"`
	IsRoot         bool   `json:"is_root"`
	CreatedAt      int64  `json:"created_at"`
	LastLoginAt    int64  `json:"last_login_at"`
}

// ListRootUsers returns users across every tenant. Only the Root admin API
// calls this; ordinary tenant-scoped queries stay unchanged.
func ListRootUsers(filter RootUserListFilter) ([]RootUserListItem, int64, error) {
	base := func() *gorm.DB {
		query := DB.Table("users AS u").
			Joins("LEFT JOIN tenants AS t ON t.id = u.tenant_id").
			Where("u.deleted_at IS NULL")
		if filter.TenantID > 0 {
			query = query.Where("u.tenant_id = ?", filter.TenantID)
		}
		if code := strings.TrimSpace(filter.Tenant); code != "" {
			query = query.Where("t.code = ?", code)
		}
		if kw := strings.TrimSpace(filter.Keyword); kw != "" {
			pattern := "%" + sanitizeLikePatternValue(kw) + "%"
			query = query.Where("(u.username LIKE ? ESCAPE '!' OR u.email LIKE ? ESCAPE '!' OR u.display_name LIKE ? ESCAPE '!')", pattern, pattern, pattern)
		}
		if filter.Status != nil {
			query = query.Where("u.status = ?", *filter.Status)
		}
		return query
	}
	var total int64
	if err := base().Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page, pageSize := filter.Page, filter.PageSize
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 20
	}
	var users []User
	if err := base().Select("u.*").Order("u.id ASC").Offset((page - 1) * pageSize).Limit(pageSize).Scan(&users).Error; err != nil {
		return nil, 0, err
	}
	if len(users) == 0 {
		return []RootUserListItem{}, total, nil
	}
	userIDs := make([]int, 0, len(users))
	tenantIDs := make([]int64, 0, len(users))
	for _, u := range users {
		userIDs = append(userIDs, u.Id)
		tenantIDs = append(tenantIDs, int64(u.TenantId))
	}
	var members []TenantMember
	if err := DB.Where("user_id IN ? AND role = ?", userIDs, "owner").Find(&members).Error; err == nil {
		_ = members
	}
	ownerSet := make(map[int]bool, len(members))
	for _, m := range members {
		ownerSet[m.UserId] = true
	}
	tenants := make(map[int64]Tenant, len(tenantIDs))
	var tenantRows []Tenant
	if err := DB.Where("id IN ?", tenantIDs).Find(&tenantRows).Error; err == nil {
		for _, t := range tenantRows {
			tenants[t.Id] = t
		}
	}
	items := make([]RootUserListItem, 0, len(users))
	for _, u := range users {
		tenant := tenants[int64(u.TenantId)]
		identity := "member"
		if ownerSet[u.Id] || u.Role >= common.RoleRootUser {
			identity = "owner"
		}
		items = append(items, RootUserListItem{
			Id:             u.Id,
			Username:       u.Username,
			DisplayName:    u.DisplayName,
			Email:          u.Email,
			Role:           u.Role,
			Status:         u.Status,
			Quota:          u.Quota,
			Group:          u.Group,
			TenantId:       int64(u.TenantId),
			TenantCode:     tenant.Code,
			TenantName:     tenant.Name,
			TenantType:     tenant.Type,
			TenantIdentity: identity,
			IsRoot:         u.Role >= common.RoleRootUser,
			CreatedAt:      u.CreatedAt,
			LastLoginAt:    u.LastLoginAt,
		})
	}
	return items, total, nil
}

func sanitizeLikePatternValue(value string) string {
	value = strings.ReplaceAll(value, "!", "!!")
	value = strings.ReplaceAll(value, "%", "!%")
	value = strings.ReplaceAll(value, "_", "!_")
	return value
}

func isLastOwnerOfEnabledTenantTx(tx *gorm.DB, user *User) (bool, error) {
	var member TenantMember
	if err := tx.Where("user_id = ? AND role = ?", user.Id, "owner").First(&member).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}
	var tenant Tenant
	if err := tx.First(&tenant, member.TenantId).Error; err != nil || tenant.Status != TenantStatusEnabled {
		return false, nil
	}
	var owners int64
	if err := tx.Model(&TenantMember{}).Where("tenant_id = ? AND role = ?", member.TenantId, "owner").Count(&owners).Error; err != nil {
		return false, err
	}
	return owners <= 1, nil
}

// RootSetUserStatus enables or disables a user in any tenant.
func RootSetUserStatus(rootUserID int, userID int, status int) (*User, error) {
	if status != common.UserStatusEnabled && status != common.UserStatusDisabled {
		return nil, errors.New("invalid user status")
	}
	var target User
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).First(&target, userID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrRootUserNotFound
			}
			return err
		}
		if target.Role >= common.RoleRootUser && status == common.UserStatusDisabled {
			return ErrCannotDisableRootUser
		}
		if status == common.UserStatusDisabled {
			lastOwner, err := isLastOwnerOfEnabledTenantTx(tx, &target)
			if err != nil {
				return err
			}
			if lastOwner {
				return ErrLastTenantOwner
			}
		}
		if target.Status == status {
			return nil
		}
		nextAuthVersion, err := IncrementUserAuthVersionWithTx(tx, target.Id)
		if err != nil {
			return err
		}
		if err := tx.Model(&User{}).Where("id = ?", target.Id).Updates(map[string]any{
			"status":       status,
			"auth_version": nextAuthVersion,
		}).Error; err != nil {
			return err
		}
		target.Status = status
		target.AuthVersion = nextAuthVersion
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := PublishUserAuthCache(target.Id); err != nil {
		common.SysError(common.LogText("publish user auth cache after root status update failed: %s", err.Error()))
	}
	if status == common.UserStatusDisabled {
		if _, err := RevokeAllUserSessions(target.Id, "root_disabled"); err != nil {
			common.SysError(common.LogText("revoke sessions after root disable failed: %s", err.Error()))
		}
	}
	return &target, nil
}

// RootResetUserPassword sets a new password chosen by Root, revokes sessions
// and PATs, and preserves model API keys.
func RootResetUserPassword(rootUserID int, userID int, newPassword string) (*User, int64, error) {
	if err := common.ValidateNewAccountPassword(newPassword); err != nil {
		return nil, 0, err
	}
	hashed, err := common.HashAccountPassword(newPassword)
	if err != nil {
		return nil, 0, err
	}
	var target User
	var revokedPATs int64
	err = DB.Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).First(&target, userID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrRootUserNotFound
			}
			return err
		}
		nextAuthVersion, err := IncrementUserAuthVersionWithTx(tx, target.Id)
		if err != nil {
			return err
		}
		if err := tx.Model(&User{}).Where("id = ?", target.Id).Updates(map[string]any{
			"password":     hashed,
			"auth_version": nextAuthVersion,
		}).Error; err != nil {
			return err
		}
		target.Password = hashed
		target.AuthVersion = nextAuthVersion
		revokedPATs, err = DeleteUserAccessTokensWithTx(tx, target.Id)
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	if err := PublishUserAuthCache(target.Id); err != nil {
		common.SysError(common.LogText("publish user auth cache after root password reset failed: %s", err.Error()))
	}
	if _, err := RevokeAllUserSessions(target.Id, "root_password_reset"); err != nil {
		common.SysError(common.LogText("revoke sessions after root password reset failed: %s", err.Error()))
	}
	return &target, revokedPATs, nil
}
