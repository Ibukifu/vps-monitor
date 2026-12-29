package public

import (
	"github.com/go-webauthn/webauthn/protocol"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/monitor-monitor/monitor/database/accounts"
	"github.com/monitor-monitor/monitor/database/auditlog"
	"github.com/monitor-monitor/monitor/database/dbcore"
	"github.com/monitor-monitor/monitor/database/models"
	"github.com/monitor-monitor/monitor/utils"
	"github.com/monitor-monitor/monitor/web/api"
)

const passkeySessionTTL = 5 * time.Minute

type passkeySessionEntry struct {
	data      *webauthn.SessionData
	userUUID  string
	name      string
	expiresAt time.Time
}

var (
	passkeySessions sync.Map // map[string]passkeySessionEntry
)

type webauthnUser struct {
	user  models.User
	creds []webauthn.Credential
}

func (u *webauthnUser) WebAuthnID() []byte                         { return []byte(u.user.UUID) }
func (u *webauthnUser) WebAuthnName() string                       { return u.user.Username }
func (u *webauthnUser) WebAuthnDisplayName() string                { return u.user.Username }
func (u *webauthnUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }
func (u *webauthnUser) WebAuthnIcon() string                       { return "" }

func newWebAuthnForRequest(c *gin.Context) (*webauthn.WebAuthn, error) {
	host := c.Request.Host
	if fwdHost := c.GetHeader("X-Forwarded-Host"); fwdHost != "" {
		host = strings.TrimSpace(strings.Split(fwdHost, ",")[0])
	}
	rpID := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		rpID = h
	}
	scheme := utils.GetScheme(c)
	origin := scheme + "://" + host

	return webauthn.New(&webauthn.Config{
		RPDisplayName: "VPS Monitor",
		RPID:          rpID,
		RPOrigins:     []string{origin},
	})
}

func randomStateID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func savePasskeySession(entry passkeySessionEntry) string {
	now := time.Now()
	passkeySessions.Range(func(k, v any) bool {
		if e, ok := v.(passkeySessionEntry); ok && now.After(e.expiresAt) {
			passkeySessions.Delete(k)
		}
		return true
	})
	id := randomStateID()
	entry.expiresAt = now.Add(passkeySessionTTL)
	passkeySessions.Store(id, entry)
	return id
}

func takePasskeySession(id string) (passkeySessionEntry, bool) {
	v, ok := passkeySessions.LoadAndDelete(id)
	if !ok {
		return passkeySessionEntry{}, false
	}
	e, ok := v.(passkeySessionEntry)
	if !ok || time.Now().After(e.expiresAt) {
		return passkeySessionEntry{}, false
	}
	return e, true
}

func loadUserWebAuthnCredentials(userUUID string) ([]webauthn.Credential, error) {
	db := dbcore.GetDBInstance()
	var rows []models.PasskeyCredential
	if err := db.Where("user_uuid = ?", userUUID).Find(&rows).Error; err != nil {
		return nil, err
	}
	creds := make([]webauthn.Credential, 0, len(rows))
	for _, row := range rows {
		var cred webauthn.Credential
		if err := json.Unmarshal([]byte(row.CredentialJSON), &cred); err == nil {
			creds = append(creds, cred)
		}
	}
	return creds, nil
}

// PasskeyRegisterBegin: 管理员发起绑定
func PasskeyRegisterBegin(c *gin.Context) {
	userUUID := c.GetString("uuid")
	if userUUID == "" || userUUID == "00000000-0000-0000-0000-000000000000" {
		api.RespondError(c, http.StatusUnauthorized, "Please login with password first")
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	_ = c.ShouldBindJSON(&req)
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "Passkey " + time.Now().Format("2006-01-02 15:04")
	}

	user, err := accounts.GetUserByUUID(userUUID)
	if err != nil {
		api.RespondError(c, http.StatusNotFound, "User not found")
		return
	}
	creds, err := loadUserWebAuthnCredentials(userUUID)
	if err != nil {
		api.RespondError(c, http.StatusInternalServerError, err.Error())
		return
	}
	w, err := newWebAuthnForRequest(c)
	if err != nil {
		api.RespondError(c, http.StatusBadRequest, "WebAuthn init failed: "+err.Error())
		return
	}

	waUser := &webauthnUser{user: user, creds: creds}
	options, sessionData, err := w.BeginRegistration(
    waUser,
    webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
)
	if err != nil {
		api.RespondError(c, http.StatusInternalServerError, "BeginRegistration failed: "+err.Error())
		return
	}
	stateID := savePasskeySession(passkeySessionEntry{
		data:     sessionData,
		userUUID: userUUID,
		name:     name,
	})
	api.RespondSuccess(c, gin.H{"state": stateID, "options": options})
}

// PasskeyRegisterFinish: 完成绑定并写入数据库
func PasskeyRegisterFinish(c *gin.Context) {
	stateID := c.Query("state")
	entry, ok := takePasskeySession(stateID)
	if !ok || entry.userUUID == "" || entry.userUUID != c.GetString("uuid") {
		api.RespondError(c, http.StatusBadRequest, "Invalid or expired passkey registration state")
		return
	}
	user, err := accounts.GetUserByUUID(entry.userUUID)
	if err != nil {
		api.RespondError(c, http.StatusNotFound, "User not found")
		return
	}
	creds, err := loadUserWebAuthnCredentials(entry.userUUID)
	if err != nil {
		api.RespondError(c, http.StatusInternalServerError, err.Error())
		return
	}
	w, err := newWebAuthnForRequest(c)
	if err != nil {
		api.RespondError(c, http.StatusBadRequest, err.Error())
		return
	}

	waUser := &webauthnUser{user: user, creds: creds}
	cred, err := w.FinishRegistration(waUser, *entry.data, c.Request)
	if err != nil {
		api.RespondError(c, http.StatusBadRequest, "Passkey verification failed: "+err.Error())
		return
	}
	credJSON, err := json.Marshal(cred)
	if err != nil {
		api.RespondError(c, http.StatusInternalServerError, err.Error())
		return
	}
	record := models.PasskeyCredential{
		UserUUID:       entry.userUUID,
		CredentialID:   base64.RawURLEncoding.EncodeToString(cred.ID),
		Name:           entry.name,
		CredentialJSON: string(credJSON),
		CreatedAt:      models.FromTime(time.Now()),
	}
	if err := dbcore.GetDBInstance().Create(&record).Error; err != nil {
		api.RespondError(c, http.StatusInternalServerError, "Failed to save passkey: "+err.Error())
		return
	}
	auditlog.Log(c.ClientIP(), entry.userUUID, "registered passkey: "+entry.name, "info")
	api.RespondSuccess(c, gin.H{"id": record.ID, "name": record.Name})
}

// PasskeyList: 获取当前管理员已绑定的 Passkey 列表
func PasskeyList(c *gin.Context) {
	userUUID := c.GetString("uuid")
	var rows []models.PasskeyCredential
	if err := dbcore.GetDBInstance().
		Select("id", "name", "credential_id", "created_at").
		Where("user_uuid = ?", userUUID).
		Order("id DESC").
		Find(&rows).Error; err != nil {
		api.RespondError(c, http.StatusInternalServerError, err.Error())
		return
	}
	api.RespondSuccess(c, rows)
}

// PasskeyDelete: 删除指定的 Passkey
func PasskeyDelete(c *gin.Context) {
	userUUID := c.GetString("uuid")
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		api.RespondError(c, http.StatusBadRequest, "Invalid passkey id")
		return
	}
	res := dbcore.GetDBInstance().
		Where("id = ? AND user_uuid = ?", id, userUUID).
		Delete(&models.PasskeyCredential{})
	if res.Error != nil {
		api.RespondError(c, http.StatusInternalServerError, res.Error.Error())
		return
	}
	if res.RowsAffected == 0 {
		api.RespondError(c, http.StatusNotFound, "Passkey not found")
		return
	}
	auditlog.Log(c.ClientIP(), userUUID, "deleted passkey #"+strconv.FormatUint(id, 10), "warn")
	api.RespondSuccess(c, nil)
}

// PasskeyLoginBegin: 公开免密登录开始（Discoverable Credential）
func PasskeyLoginBegin(c *gin.Context) {
	w, err := newWebAuthnForRequest(c)
	if err != nil {
		api.RespondError(c, http.StatusBadRequest, err.Error())
		return
	}
	options, sessionData, err := w.BeginDiscoverableLogin()
	if err != nil {
		api.RespondError(c, http.StatusInternalServerError, "BeginDiscoverableLogin failed: "+err.Error())
		return
	}
	stateID := savePasskeySession(passkeySessionEntry{data: sessionData})
	api.RespondSuccess(c, gin.H{"state": stateID, "options": options})
}

// PasskeyLoginFinish: 公开免密登录完成，发放 session_token
func PasskeyLoginFinish(c *gin.Context) {
	stateID := c.Query("state")
	entry, ok := takePasskeySession(stateID)
	if !ok {
		api.RespondError(c, http.StatusBadRequest, "Invalid or expired passkey login state")
		return
	}
	w, err := newWebAuthnForRequest(c)
	if err != nil {
		api.RespondError(c, http.StatusBadRequest, err.Error())
		return
	}

	var matchedUserUUID string
	var matchedRow models.PasskeyCredential
	cred, err := w.FinishDiscoverableLogin(func(rawID, userHandle []byte) (webauthn.User, error) {
		credID := base64.RawURLEncoding.EncodeToString(rawID)
		var row models.PasskeyCredential
		if err := dbcore.GetDBInstance().Where("credential_id = ?", credID).First(&row).Error; err != nil {
			return nil, err
		}
		user, err := accounts.GetUserByUUID(row.UserUUID)
		if err != nil {
			return nil, err
		}
		creds, err := loadUserWebAuthnCredentials(row.UserUUID)
		if err != nil {
			return nil, err
		}
		matchedUserUUID = row.UserUUID
		matchedRow = row
		return &webauthnUser{user: user, creds: creds}, nil
	}, *entry.data, c.Request)
	if err != nil || matchedUserUUID == "" {
		api.RespondError(c, http.StatusUnauthorized, "Passkey authentication failed")
		return
	}

	// 更新 signCount，防重放
	if updatedJSON, mErr := json.Marshal(cred); mErr == nil {
		dbcore.GetDBInstance().Model(&models.PasskeyCredential{}).
			Where("id = ?", matchedRow.ID).
			Update("credential_json", string(updatedJSON))
	}

	session, err := accounts.CreateSession(matchedUserUUID, sessionCookieMaxAge, c.Request.UserAgent(), c.ClientIP(), "passkey")
	if err != nil {
		api.RespondError(c, http.StatusInternalServerError, "Failed to create session: "+err.Error())
		return
	}
	setSessionCookie(c, session, sessionCookieMaxAge)
	auditlog.Log(c.ClientIP(), matchedUserUUID, "logged in (passkey: "+matchedRow.Name+")", "login")
	api.RespondSuccess(c, gin.H{"set-cookie": gin.H{"session_token": session}})
}
