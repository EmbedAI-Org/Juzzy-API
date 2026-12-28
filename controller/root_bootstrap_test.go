package controller

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupStatusControllerTestDB(t *testing.T) {
	t.Helper()
	db := openTokenControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Setup{}, &model.User{}, &model.RootBootstrapToken{}))
}

func setupRootBootstrapHTTPTest(t *testing.T) (*gin.Engine, string) {
	t.Helper()
	random := make([]byte, 32)
	_, err := rand.Read(random)
	require.NoError(t, err)
	token := hex.EncodeToString(random)
	directory := t.TempDir()
	tokenPath := filepath.Join(directory, "root-token")
	require.NoError(t, os.WriteFile(tokenPath, []byte(token), 0o600))

	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	oldMaster, oldSQLite, oldSetup := common.IsMasterNode, common.SQLitePath, constant.Setup
	oldRedis := common.RedisEnabled
	common.IsMasterNode = true
	common.RedisEnabled = false
	common.SQLitePath = filepath.Join(directory, "http.db")
	constant.Setup = false
	t.Setenv("SQL_DSN", "local")
	t.Setenv("LOG_SQL_DSN", "")
	t.Setenv("DATABASE_COMPATIBILITY_MODE", "true")
	t.Setenv("PLATFORM_SITE_HOST", "site.test")
	t.Setenv("PLATFORM_API_HOST", "api.test")
	t.Setenv("PLATFORM_SITE_ORIGIN", "https://site.test")
	t.Setenv("PLATFORM_API_ORIGIN", "https://api.test")
	t.Setenv("ROOT_EMAIL", "root@test.invalid")
	t.Setenv("ROOT_BOOTSTRAP_TOKEN_FILE", tokenPath)
	require.NoError(t, model.InitDB())
	model.CheckSetup()

	router := gin.New()
	router.POST("/api/setup", PostSetup)
	router.GET("/api/setup", GetSetup)
	group := router.Group("/api/setup/root")
	group.Use(RootBootstrapSiteGuard())
	group.POST("/claim", ClaimRootBootstrap)
	group.POST("/enroll", EnrollRootBootstrap)
	group.POST("/activate", ActivateRootBootstrap)
	t.Cleanup(func() {
		sqlDB, err := model.DB.DB()
		if err == nil {
			require.NoError(t, sqlDB.Close())
		}
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.SetDatabaseTypes(oldMain, oldLog)
		common.IsMasterNode, common.SQLitePath, constant.Setup = oldMaster, oldSQLite, oldSetup
		common.RedisEnabled = oldRedis
	})
	return router, token
}

func rootBootstrapRequest(t *testing.T, router http.Handler, path, body, host, origin string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
	request.Host = host
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", origin)
	if cookie != nil {
		request.AddCookie(cookie)
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func TestRootBootstrapHTTPSecurityBoundaries(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router, token := setupRootBootstrapHTTPTest(t)
	password := "Correct-Horse-123!"

	for _, tc := range []struct {
		name   string
		host   string
		origin string
	}{
		{"API host", "api.test", "https://api.test"},
		{"untrusted origin", "site.test", "https://attacker.test"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := rootBootstrapRequest(t, router, "/api/setup/root/claim", `{"token":"`+token+`"}`, tc.host, tc.origin, nil)
			assert.Equal(t, http.StatusForbidden, response.Code)
			assert.NotContains(t, response.Body.String(), token)
		})
	}

	response := rootBootstrapRequest(t, router, "/api/setup/root/claim", `{"token":"`+token+`"}`, "site.test:443", "https://site.test", nil)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.NotContains(t, response.Body.String(), token)
	var claimBody struct {
		Data struct {
			CSRFToken string `json:"csrf_token"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &claimBody))
	require.NotEmpty(t, claimBody.Data.CSRFToken)
	var sessionCookie *http.Cookie
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == rootBootstrapCookieName {
			sessionCookie = cookie
		}
	}
	require.NotNil(t, sessionCookie)
	assert.True(t, sessionCookie.Secure)
	assert.True(t, sessionCookie.HttpOnly)
	assert.Equal(t, http.SameSiteStrictMode, sessionCookie.SameSite)
	assert.Equal(t, "/", sessionCookie.Path)

	replay := rootBootstrapRequest(t, router, "/api/setup/root/claim", `{"token":"`+token+`"}`, "site.test", "https://site.test", nil)
	assert.Equal(t, http.StatusUnauthorized, replay.Code)
	missingCookie := rootBootstrapRequest(t, router, "/api/setup/root/enroll", `{"csrf_token":"`+claimBody.Data.CSRFToken+`","password":"`+password+`"}`, "site.test", "https://site.test", nil)
	assert.Equal(t, http.StatusUnauthorized, missingCookie.Code)
	wrongCSRF := rootBootstrapRequest(t, router, "/api/setup/root/enroll", `{"csrf_token":"wrong","password":"`+password+`"}`, "site.test", "https://site.test", sessionCookie)
	assert.Equal(t, http.StatusUnauthorized, wrongCSRF.Code)

	enrollBody := `{"csrf_token":"` + claimBody.Data.CSRFToken + `","password":"` + password + `"}`
	response = rootBootstrapRequest(t, router, "/api/setup/root/enroll", enrollBody, "site.test", "https://site.test", sessionCookie)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.NotContains(t, response.Body.String(), password)
	var enrollment struct {
		Data struct {
			FlowToken string `json:"flow_token"`
			Secret    string `json:"secret"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &enrollment))
	require.NotEmpty(t, enrollment.Data.FlowToken)
	require.NotEmpty(t, enrollment.Data.Secret)

	wrongCode := rootBootstrapRequest(t, router, "/api/setup/root/activate", `{"csrf_token":"`+claimBody.Data.CSRFToken+`","flow_token":"`+enrollment.Data.FlowToken+`","code":"000000"}`, "site.test", "https://site.test", sessionCookie)
	assert.Equal(t, http.StatusUnauthorized, wrongCode.Code)
	var root model.User
	require.NoError(t, model.DB.Where("username = ?", "root").First(&root).Error)
	assert.Equal(t, common.UserStatusDisabled, root.Status)

	code, err := totp.GenerateCode(enrollment.Data.Secret, time.Now())
	require.NoError(t, err)
	activateBody := `{"csrf_token":"` + claimBody.Data.CSRFToken + `","flow_token":"` + enrollment.Data.FlowToken + `","code":"` + code + `"}`
	crossSite := rootBootstrapRequest(t, router, "/api/setup/root/activate", activateBody, "api.test", "https://site.test", sessionCookie)
	assert.Equal(t, http.StatusForbidden, crossSite.Code)
	response = rootBootstrapRequest(t, router, "/api/setup/root/activate", activateBody, "site.test", "https://site.test", sessionCookie)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.NotContains(t, response.Body.String(), password)
	assert.NotNil(t, model.GetSetup())
	require.NoError(t, model.DB.First(&root, root.Id).Error)
	assert.Equal(t, common.UserStatusEnabled, root.Status)

	response = rootBootstrapRequest(t, router, "/api/setup/root/activate", activateBody, "site.test", "https://site.test", sessionCookie)
	assert.Equal(t, http.StatusUnauthorized, response.Code)
	legacy := rootBootstrapRequest(t, router, "/api/setup", `{"username":"root","password":"123456","confirmPassword":"123456"}`, "site.test", "https://site.test", nil)
	assert.Equal(t, http.StatusGone, legacy.Code)
}

func TestPendingRootCannotResetPassword(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router, _ := setupRootBootstrapHTTPTest(t)
	router.POST("/fixture-reset", ResetPassword)
	var root model.User
	require.NoError(t, model.DB.Where("username = ?", "root").First(&root).Error)
	require.Empty(t, root.Password)
	code := common.GenerateVerificationCode(0)
	common.RegisterVerificationCodeWithKey(model.NormalizeEmail(root.Email), code, common.PasswordResetPurpose)
	body := `{"email":"` + root.Email + `","token":"` + code + `"}`
	response := rootBootstrapRequest(t, router, "/fixture-reset", body, "site.test", "https://site.test", nil)
	assert.Equal(t, http.StatusOK, response.Code)
	var result struct {
		Success bool `json:"success"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	assert.False(t, result.Success)
	require.NoError(t, model.DB.First(&root, root.Id).Error)
	assert.Empty(t, root.Password)
}

func TestSetupStatusReflectsActivationFromAnotherProcess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router, token := setupRootBootstrapHTTPTest(t)
	claim, err := model.ClaimRootBootstrap(token)
	require.NoError(t, err)
	enrollment, err := model.EnrollRootBootstrap(claim.SessionToken, claim.CSRFToken, "Other-Process-Password-123!")
	require.NoError(t, err)
	code, err := totp.GenerateCode(enrollment.Secret, time.Now())
	require.NoError(t, err)
	require.NoError(t, model.ActivateRootBootstrap(claim.SessionToken, claim.CSRFToken, enrollment.FlowToken, code))
	constant.Setup = false
	router.GET("/api/status", GetStatus)

	// The very first status request on this node must observe the other node's
	// committed activation without visiting /api/setup first.
	statusResponse := httptest.NewRecorder()
	router.ServeHTTP(statusResponse, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	require.Equal(t, http.StatusOK, statusResponse.Code)
	var statusResult struct {
		Data struct {
			Setup bool `json:"setup"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(statusResponse.Body.Bytes(), &statusResult))
	assert.True(t, statusResult.Data.Setup)

	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/setup", nil))
	require.Equal(t, http.StatusOK, response.Code)
	var result struct {
		Data Setup `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	assert.True(t, result.Data.Status)
	assert.False(t, result.Data.RootBootstrapPending)
	assert.False(t, constant.Setup, "request handlers must not mutate the legacy global flag")

	var wait sync.WaitGroup
	start := make(chan struct{})
	for range 4 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			parallelResponse := httptest.NewRecorder()
			router.ServeHTTP(parallelResponse, httptest.NewRequest(http.MethodGet, "/api/setup", nil))
			assert.Equal(t, http.StatusOK, parallelResponse.Code)
		}()
	}
	close(start)
	wait.Wait()
}
