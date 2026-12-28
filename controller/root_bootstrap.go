package controller

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

const rootBootstrapCookieName = "__Host-juzzy_root_bootstrap"

func RootBootstrapSiteGuard() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Header("Referrer-Policy", "no-referrer")
		c.Header("X-Content-Type-Options", "nosniff")
		expected := model.GetPlatformSiteOrigin()
		site, err := url.Parse(expected)
		originValues := c.Request.Header.Values("Origin")
		hostMatches := err == nil && strings.EqualFold(c.Request.Host, site.Host)
		if !hostMatches && err == nil && site.Scheme == "https" && site.Port() == "" {
			if host, port, splitErr := net.SplitHostPort(c.Request.Host); splitErr == nil && port == "443" && strings.EqualFold(host, site.Hostname()) {
				hostMatches = true
			}
		}
		if err != nil || site.Scheme != "https" || !hostMatches || len(originValues) != 1 || originValues[0] != expected || c.GetHeader("Sec-Fetch-Site") == "cross-site" {
			rootBootstrapError(c, http.StatusForbidden, "Root activation is only available on the platform site over HTTPS.")
			return
		}
		c.Next()
	}
}

func rootBootstrapError(c *gin.Context, status int, message string) {
	c.AbortWithStatusJSON(status, gin.H{"success": false, "message": message})
}

func rootBootstrapCookie(c *gin.Context) (string, bool) {
	cookie, err := c.Cookie(rootBootstrapCookieName)
	return cookie, err == nil && cookie != ""
}

func setRootBootstrapCookie(c *gin.Context, token string, expiresAt int64) {
	expires := time.Unix(expiresAt, 0)
	http.SetCookie(c.Writer, &http.Cookie{
		Name: rootBootstrapCookieName, Value: token, Path: "/", Expires: expires,
		MaxAge: max(int(time.Until(expires).Seconds()), 1), Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
}

func clearRootBootstrapCookie(c *gin.Context) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name: rootBootstrapCookieName, Value: "", Path: "/", MaxAge: -1,
		Expires: time.Unix(1, 0), Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
}

func ClaimRootBootstrap(c *gin.Context) {
	var request struct {
		Token string `json:"token"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		rootBootstrapError(c, http.StatusBadRequest, "Invalid parameters")
		return
	}
	claim, err := model.ClaimRootBootstrap(request.Token)
	if err != nil {
		rootBootstrapError(c, http.StatusUnauthorized, model.ErrRootBootstrapInvalid.Error())
		return
	}
	setRootBootstrapCookie(c, claim.SessionToken, claim.ExpiresAt)
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": gin.H{
		"csrf_token": claim.CSRFToken, "expires_at": claim.ExpiresAt,
	}})
}

func EnrollRootBootstrap(c *gin.Context) {
	sessionToken, ok := rootBootstrapCookie(c)
	if !ok {
		rootBootstrapError(c, http.StatusUnauthorized, model.ErrRootBootstrapInvalid.Error())
		return
	}
	var request struct {
		CSRFToken string `json:"csrf_token"`
		Password  string `json:"password"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		rootBootstrapError(c, http.StatusBadRequest, "Invalid parameters")
		return
	}
	enrollment, err := model.EnrollRootBootstrap(sessionToken, request.CSRFToken, request.Password)
	if err != nil {
		if errors.Is(err, common.ErrAccountPasswordLength) || errors.Is(err, common.ErrPasswordLegacyLimit) {
			rootBootstrapError(c, http.StatusBadRequest, err.Error())
			return
		}
		clearRootBootstrapCookie(c)
		rootBootstrapError(c, http.StatusUnauthorized, model.ErrRootBootstrapInvalid.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": enrollment})
}

func ActivateRootBootstrap(c *gin.Context) {
	sessionToken, ok := rootBootstrapCookie(c)
	if !ok {
		rootBootstrapError(c, http.StatusUnauthorized, model.ErrRootBootstrapInvalid.Error())
		return
	}
	var request struct {
		CSRFToken string `json:"csrf_token"`
		FlowToken string `json:"flow_token"`
		Code      string `json:"code"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		rootBootstrapError(c, http.StatusBadRequest, "Invalid parameters")
		return
	}
	err := model.ActivateRootBootstrap(sessionToken, request.CSRFToken, request.FlowToken, request.Code)
	if err != nil {
		if errors.Is(err, model.ErrRootBootstrapCodeInvalid) {
			rootBootstrapError(c, http.StatusUnauthorized, err.Error())
			return
		}
		clearRootBootstrapCookie(c)
		rootBootstrapError(c, http.StatusUnauthorized, model.ErrRootBootstrapInvalid.Error())
		return
	}
	clearRootBootstrapCookie(c)
	constant.Setup = true
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "Root activation completed. Sign in with your new credentials.", "data": nil})
}
