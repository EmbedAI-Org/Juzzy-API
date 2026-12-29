package controller

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

func parseTenantIDParam(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid tenant id"))
		return 0, false
	}
	return id, true
}

// tenantTranslatedErrors lists model errors whose text is also a locale key,
// so the web console can show them in the active language.
var tenantTranslatedErrors = []error{
	model.ErrTenantNotFound,
	model.ErrTenantCodeExists,
	model.ErrTenantCodeInvalid,
	model.ErrTenantCodeReserved,
	model.ErrTenantTypeInvalid,
	model.ErrTenantCodeImmutable,
	model.ErrTenantTypeImmutable,
	model.ErrTenantStatusImmutable,
	model.ErrPlatformTenantProtected,
	model.ErrTenantNotDisabled,
	model.ErrTenantHasActiveUsers,
	model.ErrTenantHasBalance,
	model.ErrTenantHasUnsettledAccounting,
	model.ErrTenantDomainDuplicate,
	model.ErrTenantDomainInvalid,
	model.ErrTenantDomainChallengeExpired,
	model.ErrTenantDomainChallengeInvalid,
	model.ErrTenantDomainInUse,
	model.ErrOwnerInvitationNotFound,
	model.ErrOwnerInvitationNotPending,
	model.ErrOwnerInvitationExpired,
	model.ErrOwnerInvitationHostMismatch,
	model.ErrOwnerAlreadyAssigned,
	model.ErrOwnerNotFound,
	model.ErrLastOwnerRemoval,
	model.ErrTenantUserNotAvailable,
	model.ErrOwnerEmailInUse,
	model.ErrOwnerUsernameInvalid,
	model.ErrOwnerUsernameInUse,
	common.ErrAccountPasswordLength,
	common.ErrPasswordLegacyLimit,
	model.ErrSettlementRuleInvalid,
	model.ErrSettlementRuleContinuity,
	model.ErrTenantSiteDomainRequired,
	model.ErrTenantOwnerRequired,
	model.ErrTenantDefaultRuleRequired,
	model.ErrTenantAlreadyEnabled,
	model.ErrDomainNotFound,
	model.ErrDomainOwnershipMismatch,
	model.ErrDomainPurposeInvalid,
	model.ErrDomainNotVerified,
	model.ErrDomainNotTransferable,
	model.ErrPlatformDomainImmutable,
	model.ErrTenantDisabled,
	model.ErrDomainPointerMismatch,
	model.ErrDomainVersionConflict,
	model.ErrTenantSettingUnknown,
	model.ErrTenantSettingReadOnly,
	model.ErrTenantSettingGlobalOnly,
	model.ErrTenantSettingInvalidValue,
	model.ErrTenantSettingInvalid,
	model.ErrTenantSettingUnsafeContent,
	model.ErrTenantSettingPlatformNameRequired,
	model.ErrTenantSettingsPayloadInvalid,
	model.ErrTenantBrandPlatformOnly,
	model.ErrTenantBrandRootOnly,
	model.ErrTenantChannelTypeNotAllowed,
	model.ErrTenantChannelNotImplemented,
	model.ErrTenantPricingReadOnly,
	model.ErrTenantPrepaidOrderNotAvailable,
	model.ErrTenantRedemptionNotFound,
	model.ErrTenantRedemptionNotInvalidatable,
}

// tenantErrorMessage keeps the English text in message for API callers and
// adds message_key for the web console to translate.
func tenantErrorMessage(err error) error {
	if err == nil {
		return nil
	}
	var message *common.Message
	if errors.As(err, &message) {
		return err
	}
	for _, known := range tenantTranslatedErrors {
		if errors.Is(err, known) {
			return common.NewMessage(known.Error())
		}
	}
	return err
}

func writeTenantAdminError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, model.ErrTenantNotFound), errors.Is(err, model.ErrDomainNotFound),
		errors.Is(err, model.ErrOwnerInvitationNotFound), errors.Is(err, model.ErrOwnerNotFound):
		common.ApiErrorStatus(c, http.StatusNotFound, tenantErrorMessage(err))
	case errors.Is(err, model.ErrPlatformTenantProtected), errors.Is(err, model.ErrTenantBrandPlatformOnly),
		errors.Is(err, model.ErrTenantBrandRootOnly):
		common.ApiErrorStatus(c, http.StatusForbidden, tenantErrorMessage(err))
	case errors.Is(err, model.ErrTenantCodeExists), errors.Is(err, model.ErrTenantDomainDuplicate),
		errors.Is(err, model.ErrTenantCodeImmutable), errors.Is(err, model.ErrTenantTypeImmutable),
		errors.Is(err, model.ErrTenantStatusImmutable), errors.Is(err, model.ErrTenantNotDisabled),
		errors.Is(err, model.ErrTenantHasActiveUsers), errors.Is(err, model.ErrTenantHasBalance),
		errors.Is(err, model.ErrTenantHasUnsettledAccounting),
		errors.Is(err, model.ErrTenantDomainInUse), errors.Is(err, model.ErrDomainVersionConflict),
		errors.Is(err, model.ErrOwnerInvitationNotPending), errors.Is(err, model.ErrOwnerAlreadyAssigned),
		errors.Is(err, model.ErrOwnerUsernameInUse):
		common.ApiErrorStatus(c, http.StatusConflict, tenantErrorMessage(err))
	case errors.Is(err, model.ErrTenantCodeInvalid), errors.Is(err, model.ErrTenantCodeReserved), errors.Is(err, model.ErrTenantTypeInvalid),
		errors.Is(err, model.ErrTenantDomainInvalid), errors.Is(err, model.ErrDomainOwnershipMismatch),
		errors.Is(err, model.ErrDomainPurposeInvalid), errors.Is(err, model.ErrDomainNotVerified),
		errors.Is(err, model.ErrDomainPointerMismatch), errors.Is(err, model.ErrDomainNotTransferable),
		errors.Is(err, model.ErrPlatformDomainImmutable), errors.Is(err, model.ErrOwnerInvitationExpired),
		errors.Is(err, model.ErrTenantDomainChallengeExpired), errors.Is(err, model.ErrTenantDomainChallengeInvalid),
		errors.Is(err, model.ErrOwnerInvitationHostMismatch), errors.Is(err, model.ErrTenantUserNotAvailable),
		errors.Is(err, model.ErrOwnerEmailInUse), errors.Is(err, model.ErrOwnerUsernameInvalid),
		errors.Is(err, common.ErrAccountPasswordLength), errors.Is(err, common.ErrPasswordLegacyLimit),
		errors.Is(err, model.ErrLastOwnerRemoval),
		errors.Is(err, model.ErrSettlementRuleInvalid), errors.Is(err, model.ErrSettlementRuleContinuity),
		errors.Is(err, model.ErrTenantSettingUnsafeContent), errors.Is(err, model.ErrTenantSettingPlatformNameRequired),
		errors.Is(err, model.ErrTenantSiteDomainRequired), errors.Is(err, model.ErrTenantOwnerRequired),
		errors.Is(err, model.ErrTenantDefaultRuleRequired), errors.Is(err, model.ErrTenantAlreadyEnabled),
		errors.Is(err, model.ErrOwnerInvitationExpired):
		common.ApiErrorStatus(c, http.StatusBadRequest, tenantErrorMessage(err))
	default:
		common.ApiError(c, tenantErrorMessage(err))
	}
}

func ListTenants(c *gin.Context) {
	tenants, err := model.ListTenants()
	if err != nil {
		writeTenantAdminError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": tenants, "total": len(tenants)})
}

func CreateTenant(c *gin.Context) {
	var input model.CreateTenantInput
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid parameters"))
		return
	}
	tenant, domains, err := model.CreateTenant(input)
	if err != nil {
		writeTenantAdminError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"tenant": tenant, "domains": domains})
}

func GetTenant(c *gin.Context) {
	id, ok := parseTenantIDParam(c)
	if !ok {
		return
	}
	tenant, domains, err := model.GetTenantAdminById(id)
	if err != nil {
		writeTenantAdminError(c, err)
		return
	}
	members, err := model.ListTenantMembers(id)
	if err != nil {
		writeTenantAdminError(c, err)
		return
	}
	payload := gin.H{"tenant": tenant, "domains": domains, "members": members}
	if rule, err := model.GetDefaultSettlementRule(id); err == nil {
		payload["default_rule"] = rule
	}
	common.ApiSuccess(c, payload)
}

func UpdateTenant(c *gin.Context) {
	id, ok := parseTenantIDParam(c)
	if !ok {
		return
	}
	var input model.UpdateTenantInput
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid parameters"))
		return
	}
	tenant, err := model.UpdateTenant(id, input)
	if err != nil {
		writeTenantAdminError(c, err)
		return
	}
	common.ApiSuccess(c, tenant)
}

func DisableTenant(c *gin.Context) {
	id, ok := parseTenantIDParam(c)
	if !ok {
		return
	}
	tenant, err := model.DisableTenant(id)
	if err != nil {
		writeTenantAdminError(c, err)
		return
	}
	common.ApiSuccess(c, tenant)
}

func EnableTenant(c *gin.Context) {
	id, ok := parseTenantIDParam(c)
	if !ok {
		return
	}
	tenant, err := model.EnableTenant(id)
	if err != nil {
		writeTenantAdminError(c, err)
		return
	}
	common.ApiSuccess(c, tenant)
}

func SoftDeleteTenant(c *gin.Context) {
	id, ok := parseTenantIDParam(c)
	if !ok {
		return
	}
	if err := model.SoftDeleteTenant(id, c.GetInt("id")); err != nil {
		writeTenantAdminError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"id": id})
}

func BindTenantDomain(c *gin.Context) {
	id, ok := parseTenantIDParam(c)
	if !ok {
		return
	}
	var req struct {
		Purpose      string `json:"purpose"`
		Host         string `json:"host"`
		PublicOrigin string `json:"public_origin"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid parameters"))
		return
	}
	domain, err := model.BindTenantDomain(id, strings.TrimSpace(req.Purpose), req.Host, req.PublicOrigin)
	if err != nil {
		writeTenantAdminError(c, err)
		return
	}
	common.ApiSuccess(c, domain)
}

func BeginTenantDomainVerification(c *gin.Context) {
	id, ok := parseTenantIDParam(c)
	if !ok {
		return
	}
	domainID, err := strconv.ParseInt(c.Param("domainId"), 10, 64)
	if err != nil || domainID <= 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid domain id"))
		return
	}
	challenge, err := model.GenerateDomainVerificationChallenge(id, domainID)
	if err != nil {
		writeTenantAdminError(c, err)
		return
	}
	common.ApiSuccess(c, challenge)
}

func ConfirmTenantDomainVerification(c *gin.Context) {
	id, ok := parseTenantIDParam(c)
	if !ok {
		return
	}
	domainID, err := strconv.ParseInt(c.Param("domainId"), 10, 64)
	if err != nil || domainID <= 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid domain id"))
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid parameters"))
		return
	}
	domain, err := model.ConfirmDomainVerification(id, domainID, req.Token)
	if err != nil {
		writeTenantAdminError(c, err)
		return
	}
	common.ApiSuccess(c, domain)
}

func ReleaseTenantDomain(c *gin.Context) {
	id, ok := parseTenantIDParam(c)
	if !ok {
		return
	}
	var req struct {
		DomainID int64 `json:"domain_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.DomainID <= 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid parameters"))
		return
	}
	domain, err := model.ReleaseUnusedDomain(id, req.DomainID)
	if err != nil {
		writeTenantAdminError(c, err)
		return
	}
	common.ApiSuccess(c, domain)
}

func TransferTenantDomain(c *gin.Context) {
	id, ok := parseTenantIDParam(c)
	if !ok {
		return
	}
	var req struct {
		FromTenantID    int64  `json:"from_tenant_id"`
		DomainID        int64  `json:"domain_id"`
		Reason          string `json:"reason"`
		VerificationRef string `json:"verification_ref"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.DomainID <= 0 || req.FromTenantID <= 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid parameters"))
		return
	}
	if err := model.TransferUsedDomain(id, req.FromTenantID, req.DomainID, c.GetInt("id"), req.Reason, req.VerificationRef); err != nil {
		writeTenantAdminError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"domain_id": req.DomainID, "to_tenant_id": id})
}

// applyPathModeInvitationOrigin points the invitation link at the public
// origin the Root console is being served from (plus /<code>) when the tenant
// has no verified site domain, matching how other tenant links are shown.
func applyPathModeInvitationOrigin(c *gin.Context, tenantID int64, result *model.OwnerInvitationResult) {
	if result == nil || result.SiteHost != "" {
		return
	}
	tenant, err := model.GetTenantById(tenantID)
	if err != nil || tenant.Code == "" {
		return
	}
	if origin, ok := middleware.TenantPublicOriginForRequest(c); ok && origin != "" {
		result.SiteOrigin = strings.TrimRight(origin, "/") + "/" + tenant.Code
	}
}

func CreateTenantOwnerInvitation(c *gin.Context) {
	id, ok := parseTenantIDParam(c)
	if !ok {
		return
	}
	var req struct {
		Email string `json:"email"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Email) == "" {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid parameters"))
		return
	}
	result, err := model.CreateOwnerInvitation(id, req.Email, c.GetInt("id"))
	if err != nil {
		writeTenantAdminError(c, err)
		return
	}
	applyPathModeInvitationOrigin(c, id, result)
	common.ApiSuccess(c, result)
}

func CreateTenantOwner(c *gin.Context) {
	id, ok := parseTenantIDParam(c)
	if !ok {
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid parameters"))
		return
	}
	result, err := model.CreateTenantOwnerAccount(id, req.Username, req.Password, c.GetInt("id"))
	if err != nil {
		writeTenantAdminError(c, err)
		return
	}
	recordManageAudit(c, "tenant.owner_create", map[string]any{
		"tenant_id":           id,
		"user_id":             result.UserId,
		"username":            result.Username,
		"revoked_invitations": result.RevokedInvitations,
	})
	common.ApiSuccess(c, result)
}

func RevokeTenantOwnerInvitation(c *gin.Context) {
	id, ok := parseTenantIDParam(c)
	if !ok {
		return
	}
	affected, err := model.RevokeOwnerInvitation(id)
	if err != nil {
		writeTenantAdminError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"revoked": affected})
}

func ReissueTenantOwnerInvitation(c *gin.Context) {
	id, ok := parseTenantIDParam(c)
	if !ok {
		return
	}
	result, err := model.ReissueOwnerInvitation(id, c.GetInt("id"))
	if err != nil {
		writeTenantAdminError(c, err)
		return
	}
	applyPathModeInvitationOrigin(c, id, result)
	common.ApiSuccess(c, result)
}

func UpsertTenantDefaultSettlementRule(c *gin.Context) {
	id, ok := parseTenantIDParam(c)
	if !ok {
		return
	}
	var input model.UpsertSettlementRuleInput
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid parameters"))
		return
	}
	rule, err := model.UpsertDefaultSettlementRule(id, input)
	if err != nil {
		writeTenantAdminError(c, err)
		return
	}
	common.ApiSuccess(c, rule)
}

func AssignTenantOwner(c *gin.Context) {
	id, ok := parseTenantIDParam(c)
	if !ok {
		return
	}
	var req struct {
		UserID int `json:"user_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.UserID <= 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid parameters"))
		return
	}
	if err := model.AssignTenantOwner(id, req.UserID, c.GetInt("id")); err != nil {
		writeTenantAdminError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"tenant_id": id, "user_id": req.UserID})
}

func RemoveTenantOwner(c *gin.Context) {
	id, ok := parseTenantIDParam(c)
	if !ok {
		return
	}
	userID, err := strconv.Atoi(c.Param("userId"))
	if err != nil || userID <= 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid user id"))
		return
	}
	if err := model.RemoveTenantOwner(id, userID, c.GetInt("id")); err != nil {
		writeTenantAdminError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"tenant_id": id, "user_id": userID})
}
