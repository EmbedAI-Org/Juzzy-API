package controller

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

func parseTenantIDParam(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, errors.New("invalid tenant id"))
		return 0, false
	}
	return id, true
}

func writeTenantAdminError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, model.ErrTenantNotFound), errors.Is(err, model.ErrDomainNotFound),
		errors.Is(err, model.ErrOwnerInvitationNotFound), errors.Is(err, model.ErrOwnerNotFound):
		common.ApiErrorStatus(c, http.StatusNotFound, err)
	case errors.Is(err, model.ErrPlatformTenantProtected):
		common.ApiErrorStatus(c, http.StatusForbidden, err)
	case errors.Is(err, model.ErrTenantCodeExists), errors.Is(err, model.ErrTenantDomainDuplicate),
		errors.Is(err, model.ErrTenantCodeImmutable), errors.Is(err, model.ErrTenantTypeImmutable),
		errors.Is(err, model.ErrTenantStatusImmutable), errors.Is(err, model.ErrTenantNotDisabled),
		errors.Is(err, model.ErrTenantHasActiveUsers), errors.Is(err, model.ErrTenantHasBalance),
		errors.Is(err, model.ErrTenantHasUnsettledAccounting),
		errors.Is(err, model.ErrTenantDomainInUse), errors.Is(err, model.ErrDomainVersionConflict),
		errors.Is(err, model.ErrOwnerInvitationNotPending), errors.Is(err, model.ErrOwnerAlreadyAssigned):
		common.ApiErrorStatus(c, http.StatusConflict, err)
	case errors.Is(err, model.ErrTenantCodeInvalid), errors.Is(err, model.ErrTenantTypeInvalid),
		errors.Is(err, model.ErrTenantDomainInvalid), errors.Is(err, model.ErrDomainOwnershipMismatch),
		errors.Is(err, model.ErrDomainPurposeInvalid), errors.Is(err, model.ErrDomainNotVerified),
		errors.Is(err, model.ErrDomainPointerMismatch), errors.Is(err, model.ErrDomainNotTransferable),
		errors.Is(err, model.ErrPlatformDomainImmutable), errors.Is(err, model.ErrOwnerInvitationExpired),
		errors.Is(err, model.ErrTenantDomainChallengeExpired), errors.Is(err, model.ErrTenantDomainChallengeInvalid),
		errors.Is(err, model.ErrOwnerInvitationHostMismatch), errors.Is(err, model.ErrTenantUserNotAvailable),
		errors.Is(err, model.ErrOwnerEmailInUse), errors.Is(err, model.ErrLastOwnerRemoval),
		errors.Is(err, model.ErrSettlementRuleInvalid), errors.Is(err, model.ErrSettlementRuleContinuity),
		errors.Is(err, model.ErrTenantSiteDomainRequired), errors.Is(err, model.ErrTenantOwnerRequired),
		errors.Is(err, model.ErrTenantDefaultRuleRequired), errors.Is(err, model.ErrTenantAlreadyEnabled),
		errors.Is(err, model.ErrOwnerInvitationExpired):
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
	default:
		common.ApiError(c, err)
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
		common.ApiErrorStatus(c, http.StatusBadRequest, errors.New("invalid parameters"))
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
		common.ApiErrorStatus(c, http.StatusBadRequest, errors.New("invalid parameters"))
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
		common.ApiErrorStatus(c, http.StatusBadRequest, errors.New("invalid parameters"))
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
		common.ApiErrorStatus(c, http.StatusBadRequest, errors.New("invalid domain id"))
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
		common.ApiErrorStatus(c, http.StatusBadRequest, errors.New("invalid domain id"))
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, errors.New("invalid parameters"))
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
		common.ApiErrorStatus(c, http.StatusBadRequest, errors.New("invalid parameters"))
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
		common.ApiErrorStatus(c, http.StatusBadRequest, errors.New("invalid parameters"))
		return
	}
	if err := model.TransferUsedDomain(id, req.FromTenantID, req.DomainID, c.GetInt("id"), req.Reason, req.VerificationRef); err != nil {
		writeTenantAdminError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"domain_id": req.DomainID, "to_tenant_id": id})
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
		common.ApiErrorStatus(c, http.StatusBadRequest, errors.New("invalid parameters"))
		return
	}
	result, err := model.CreateOwnerInvitation(id, req.Email, c.GetInt("id"))
	if err != nil {
		writeTenantAdminError(c, err)
		return
	}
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
	common.ApiSuccess(c, result)
}

func UpsertTenantDefaultSettlementRule(c *gin.Context) {
	id, ok := parseTenantIDParam(c)
	if !ok {
		return
	}
	var input model.UpsertSettlementRuleInput
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, errors.New("invalid parameters"))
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
		common.ApiErrorStatus(c, http.StatusBadRequest, errors.New("invalid parameters"))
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
		common.ApiErrorStatus(c, http.StatusBadRequest, errors.New("invalid user id"))
		return
	}
	if err := model.RemoveTenantOwner(id, userID, c.GetInt("id")); err != nil {
		writeTenantAdminError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"tenant_id": id, "user_id": userID})
}
