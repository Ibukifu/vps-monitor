package client

import (
	"crypto/subtle"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/monitor-monitor/monitor/database/auditlog"
	"github.com/monitor-monitor/monitor/database/clients"
	"github.com/monitor-monitor/monitor/pkg/config"
	"github.com/monitor-monitor/monitor/utils"
	"github.com/monitor-monitor/monitor/web/api"
	"gorm.io/gorm"
)

type registerClientRequest struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	Group     string `json:"group"`
	MachineID string `json:"machine_id"`
}

func RegisterClient(c *gin.Context) {
	auth := strings.TrimSpace(c.GetHeader("Authorization"))
	if auth == "" {
		api.RespondError(c, 403, "Invalid AutoDiscovery Key")
		return
	}
	AutoDiscoveryKey, err := config.GetAs[string](config.AutoDiscoveryKeyKey, "")
	if err != nil {
		api.RespondError(c, 500, "Failed to get AutoDiscovery Key: "+err.Error())
		return
	}
	AutoDiscoveryKey = strings.TrimSpace(AutoDiscoveryKey)
	expectedAuth := "Bearer " + AutoDiscoveryKey
	if AutoDiscoveryKey == "" ||
		len(AutoDiscoveryKey) < 12 ||
		subtle.ConstantTimeCompare([]byte(auth), []byte(expectedAuth)) != 1 {
		api.RespondError(c, 403, "Invalid AutoDiscovery Key")
		return
	}

	var req registerClientRequest
	_ = c.ShouldBindJSON(&req)

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = strings.TrimSpace(c.Query("name"))
	}
	if name == "" {
		name = utils.GenerateRandomString(8)
	}
	if !strings.HasPrefix(name, "Auto-") {
		name = "Auto-" + name
	}

	group := strings.TrimSpace(req.Group)
	if group == "" {
		group = strings.TrimSpace(c.Query("group"))
	}

	machineID := strings.TrimSpace(req.MachineID)
	if machineID == "" {
		machineID = strings.TrimSpace(c.Query("machine_id"))
	}

	// 若上报了稳定的 machine_id 且已存在对应节点，则直接复用，避免重复创建 VPS
	if machineID != "" {
		existing, err := clients.GetClientByMachineID(machineID)
		if err == nil {
			auditlog.Log(c.ClientIP(), existing.UUID, "auto-discovery reused client: "+existing.Name, "info")
			api.RespondSuccess(c, gin.H{
				"uuid":   existing.UUID,
				"token":  existing.Token,
				"reused": true,
			})
			return
		}
		if err != gorm.ErrRecordNotFound {
			api.RespondError(c, 500, "Failed to lookup client: "+err.Error())
			return
		}
	}

	uuid, token, err := clients.CreateClientWithAutoDiscovery(name, group, machineID)
	if err != nil {
		api.RespondError(c, 500, "Failed to create client: "+err.Error())
		return
	}

	auditlog.Log(c.ClientIP(), uuid, "auto-discovery registered client: "+name, "info")
	api.RespondSuccess(c, gin.H{
		"uuid":   uuid,
		"token":  token,
		"reused": false,
	})
}
