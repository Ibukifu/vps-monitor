package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/monitor-monitor/monitor/pkg/config"
	v2 "github.com/monitor-monitor/monitor/protocol/v2"
)

var (
	telegramSendMu      sync.Mutex
	pendingTelegramSend = make(map[string]pendingTelegramOp)
)

var ErrTelegramSendNotPending = errors.New("telegram send operation is no longer pending")

type pendingTelegramOp struct {
	clientUUID string
	result     chan v2.TelegramSendResultParams
}

// SendTelegramMessage 根据后台配置自动选择直连或通过指定 Agent 节点转发发送 Telegram 消息
func SendTelegramMessage(text string) error {
	botToken, _ := config.GetAs[string](config.TelegramBotTokenKey, "")
	chatID, _ := config.GetAs[string](config.TelegramChatIDKey, "")
	relayUUID, _ := config.GetAs[string](config.TelegramRelayClientUUIDKey, "")

	botToken = strings.TrimSpace(botToken)
	chatID = strings.TrimSpace(chatID)
	relayUUID = strings.TrimSpace(relayUUID)

	if botToken == "" || chatID == "" {
		return errors.New("请先在站点设置中填写 Telegram Bot Token 和 Chat ID")
	}
	if strings.TrimSpace(text) == "" {
		return errors.New("发送内容不能为空")
	}

	if relayUUID == "" {
		return SendTelegramDirect(botToken, chatID, text, 15*time.Second)
	}
	return RequestTelegramSend(relayUUID, botToken, chatID, text, 20*time.Second)
}

// SendTelegramDirect 主控直接请求 Telegram Bot API
func SendTelegramDirect(botToken, chatID, text string, timeout time.Duration) error {
	apiURL := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", botToken)
	body, err := json.Marshal(map[string]any{
		"chat_id": chatID,
		"text":    text,
	})
	if err != nil {
		return err
	}

	client := &http.Client{Timeout: timeout}
	resp, err := client.Post(apiURL, "application/json", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("直连 Telegram API 失败: %w", err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var tgResp struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	_ = json.Unmarshal(respBody, &tgResp)
	if resp.StatusCode != http.StatusOK || !tgResp.OK {
		if tgResp.Description != "" {
			return fmt.Errorf("Telegram API 错误: %s", tgResp.Description)
		}
		return fmt.Errorf("Telegram API HTTP %d", resp.StatusCode)
	}
	return nil
}

// RequestTelegramSend 通过指定的在线 Agent 节点转发发送
func RequestTelegramSend(uuid, botToken, chatID, text string, timeout time.Duration) error {
	if !IsV2Client(uuid) || !IsAgentOnline(uuid) {
		return errors.New("所选转发 Agent 节点离线或版本过低（需更新 Agent）")
	}

	operationID := newV2EventID()
	pending := pendingTelegramOp{
		clientUUID: uuid,
		result:     make(chan v2.TelegramSendResultParams, 1),
	}
	telegramSendMu.Lock()
	pendingTelegramSend[operationID] = pending
	telegramSendMu.Unlock()
	defer func() {
		telegramSendMu.Lock()
		delete(pendingTelegramSend, operationID)
		telegramSendMu.Unlock()
	}()

	if !DispatchV2Event(uuid, v2.MethodAgentTelegramSend, v2.TelegramSendParams{
		OperationID: operationID,
		BotToken:    botToken,
		ChatID:      chatID,
		Text:        text,
	}) {
		return errors.New("向转发 Agent 节点下发任务失败")
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case res := <-pending.result:
		if !res.Success {
			if res.Error != "" {
				return errors.New("转发节点发送失败: " + res.Error)
			}
			return errors.New("转发节点发送失败")
		}
		return nil
	case <-timer.C:
		return errors.New("等待转发 Agent 节点响应超时")
	}
}

// ResolveTelegramSend 接收 Agent 回传的发送结果
func ResolveTelegramSend(uuid string, result v2.TelegramSendResultParams) error {
	result.OperationID = strings.TrimSpace(result.OperationID)
	if result.OperationID == "" {
		return errors.New("invalid telegram send result")
	}

	telegramSendMu.Lock()
	pending, ok := pendingTelegramSend[result.OperationID]
	telegramSendMu.Unlock()
	if !ok {
		return ErrTelegramSendNotPending
	}
	if pending.clientUUID != uuid {
		return fmt.Errorf("telegram send client mismatch")
	}

	select {
	case pending.result <- result:
	default:
	}
	return nil
}
