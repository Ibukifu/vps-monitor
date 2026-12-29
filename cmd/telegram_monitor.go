package cmd

import (
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
	_ "time/tzdata"

	"github.com/monitor-monitor/monitor/database/dbcore"
	"github.com/monitor-monitor/monitor/database/models"
	"github.com/monitor-monitor/monitor/pkg/config"
	agent_runtime "github.com/monitor-monitor/monitor/web/agent"
)

type tgNodeState struct {
	initialized     bool
	wasOnline       bool
	offlineSince    time.Time
	offlineAlerted  bool
	lastLoadAlert   time.Time
	lastExpireAlert time.Time
}

var (
	tgMonitorOnce sync.Once
	tgStateMu     sync.Mutex
	tgNodeStates  = make(map[string]*tgNodeState)
)

// StartTelegramMonitor 启动后台 TG 汇报与 VPS 自动续费巡检任务
func StartTelegramMonitor() {
	tgMonitorOnce.Do(func() {
		go func() {
			// 等待 45 秒让已连接节点（含转发节点）完成重连，避免重启时误报或发送失败
			time.Sleep(45 * time.Second)
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for {
				runTelegramMonitorTick()
				<-ticker.C
			}
		}()
	})
}

func getTGTimeLocation() *time.Location {
	tz, _ := config.GetAs[string](config.TelegramTimezoneKey, "Asia/Shanghai")
	tz = strings.TrimSpace(tz)
	if tz == "" {
		tz = "Asia/Shanghai"
	}
	if loc, err := time.LoadLocation(tz); err == nil {
		return loc
	}
	return time.FixedZone("CST", 8*3600)
}

func notifyTGAsync(text string) {
	go func() {
		if err := agent_runtime.SendTelegramMessage(text); err != nil {
			log.Printf("[TG Monitor] send failed: %v", err)
		}
	}()
}

func runTelegramMonitorTick() {
	db := dbcore.GetDBInstance()
	if db == nil {
		return
	}

	var clients []models.Client
	if err := db.Find(&clients).Error; err != nil {
		log.Printf("[TG Monitor] load clients failed: %v", err)
		return
	}

	offlineEnabled, _ := config.GetAs[bool](config.TelegramNotifyOfflineEnabledKey, true)
	offlineMinutes, _ := config.GetAs[int](config.TelegramOfflineMinutesKey, 3)
	if offlineMinutes <= 0 {
		offlineMinutes = 3
	}
	onlineEnabled, _ := config.GetAs[bool](config.TelegramNotifyOnlineEnabledKey, true)

	loadEnabled, _ := config.GetAs[bool](config.TelegramNotifyLoadEnabledKey, false)
	cpuThreshold, _ := config.GetAs[int](config.TelegramCPUThresholdKey, 90)
	memThreshold, _ := config.GetAs[int](config.TelegramMemThresholdKey, 90)
	diskThreshold, _ := config.GetAs[int](config.TelegramDiskThresholdKey, 90)
	loadCooldownMin, _ := config.GetAs[int](config.TelegramLoadCooldownMinutesKey, 30)
	if loadCooldownMin <= 0 {
		loadCooldownMin = 30
	}

	expireEnabled, _ := config.GetAs[bool](config.TelegramNotifyExpireEnabledKey, true)
	expireDays, _ := config.GetAs[int](config.TelegramExpireDaysKey, 3)
	if expireDays <= 0 {
		expireDays = 3
	}

	autoRenewEnabled, _ := config.GetAs[bool](config.TelegramAutoRenewEnabledKey, false)

	botToken, _ := config.GetAs[string](config.TelegramBotTokenKey, "")
	chatID, _ := config.GetAs[string](config.TelegramChatIDKey, "")
	tgReady := strings.TrimSpace(botToken) != "" && strings.TrimSpace(chatID) != ""

	reports := agent_runtime.GetLatestReport()
	now := time.Now()
	tgNowStr := now.In(getTGTimeLocation()).Format("2006-01-02 15:04:05")
	offlineDur := time.Duration(offlineMinutes) * time.Minute
	loadCooldown := time.Duration(loadCooldownMin) * time.Minute

	tgStateMu.Lock()
	defer tgStateMu.Unlock()

	for _, c := range clients {
		name := strings.TrimSpace(c.Name)
		if name == "" {
			name = c.UUID
		}
		online := agent_runtime.IsAgentOnline(c.UUID)

		st, ok := tgNodeStates[c.UUID]
		if !ok {
			st = &tgNodeState{}
			tgNodeStates[c.UUID] = st
		}

		// 1. 离线 / 重新上线检测
		if !st.initialized {
			st.initialized = true
			st.wasOnline = online
			if !online {
				st.offlineSince = now
			}
		} else if online {
			if !st.wasOnline {
				if tgReady && onlineEnabled && st.offlineAlerted {
					downDur := now.Sub(st.offlineSince).Round(time.Second)
					notifyTGAsync(fmt.Sprintf(
						"✅ 节点恢复上线\n节点：%s\n离线时长：%s\n时间：%s",
						name, downDur, tgNowStr,
					))
				}
				st.wasOnline = true
				st.offlineAlerted = false
				st.offlineSince = time.Time{}
			}
		} else {
			if st.wasOnline {
				st.wasOnline = false
				st.offlineSince = now
				st.offlineAlerted = false
			}
			if tgReady && offlineEnabled && !st.offlineAlerted && now.Sub(st.offlineSince) >= offlineDur {
				st.offlineAlerted = true
				notifyTGAsync(fmt.Sprintf(
					"🔴 节点离线告警\n节点：%s\n已离线：≥ %d 分钟\n时间：%s",
					name, offlineMinutes, tgNowStr,
				))
			}
		}

		// 2. 高负载告警（仅在线节点）
		if online && tgReady && loadEnabled && now.Sub(st.lastLoadAlert) >= loadCooldown {
			if rep, exists := reports[c.UUID]; exists && rep != nil {
				var reasons []string
				if cpuThreshold > 0 && rep.CPU.Usage >= float64(cpuThreshold) {
					reasons = append(reasons, fmt.Sprintf("CPU %.1f%% ≥ %d%%", rep.CPU.Usage, cpuThreshold))
				}
				if memThreshold > 0 && rep.Ram.Total > 0 {
					memPct := float64(rep.Ram.Used) * 100.0 / float64(rep.Ram.Total)
					if memPct >= float64(memThreshold) {
						reasons = append(reasons, fmt.Sprintf("内存 %.1f%% ≥ %d%%", memPct, memThreshold))
					}
				}
				if diskThreshold > 0 && rep.Disk.Total > 0 {
					diskPct := float64(rep.Disk.Used) * 100.0 / float64(rep.Disk.Total)
					if diskPct >= float64(diskThreshold) {
						reasons = append(reasons, fmt.Sprintf("硬盘 %.1f%% ≥ %d%%", diskPct, diskThreshold))
					}
				}
				if len(reasons) > 0 {
					st.lastLoadAlert = now
					notifyTGAsync(fmt.Sprintf(
						"⚠️ 节点高负载告警\n节点：%s\n异常：%s\n时间：%s",
						name, strings.Join(reasons, "，"), tgNowStr,
					))
				}
			}
		}

		// 3. 到期提醒 & 自动续费
		exp := time.Time(c.ExpiredAt)
		if !exp.IsZero() {
			if now.After(exp) && online && autoRenewEnabled && c.BillingCycle > 0 {
				newExp := exp.AddDate(0, 0, c.BillingCycle)
				if err := db.Model(&models.Client{}).
					Where("uuid = ?", c.UUID).
					Update("expired_at", models.LocalTime(newExp)).Error; err == nil {
					log.Printf("[TG Monitor] auto-renewed %s (%s): %s -> %s", name, c.UUID, exp.Format("2006-01-02"), newExp.Format("2006-01-02"))
					st.lastExpireAlert = time.Time{}
					if tgReady {
						notifyTGAsync(fmt.Sprintf(
							"♻️ 节点已自动续费\n节点：%s\n周期：+%d 天\n原到期：%s\n新到期：%s",
							name, c.BillingCycle, exp.Format("2006-01-02"), newExp.Format("2006-01-02"),
						))
					}
				}
			} else if tgReady && expireEnabled && now.Sub(st.lastExpireAlert) >= 24*time.Hour {
				remain := exp.Sub(now)
				if remain <= time.Duration(expireDays)*24*time.Hour {
					// 先占位 2 分钟防并发重复发，发送成功后再锁 24 小时
					st.lastExpireAlert = now.Add(-24*time.Hour + 2*time.Minute)
					remainDays := int(remain.Hours() / 24)
					var msg string
					if remain <= 0 {
						msg = fmt.Sprintf(
							"⏰ VPS 已过期提醒\n节点：%s\n到期时间：%s",
							name, exp.Format("2006-01-02"),
						)
					} else {
						msg = fmt.Sprintf(
							"⏰ VPS 即将到期提醒\n节点：%s\n剩余：约 %d 天\n到期时间：%s",
							name, remainDays, exp.Format("2006-01-02"),
						)
					}
					uuid := c.UUID
					go func(u, text string) {
						if err := agent_runtime.SendTelegramMessage(text); err != nil {
							log.Printf("[TG Monitor] send failed: %v", err)
							return
						}
						tgStateMu.Lock()
						if cur, ok := tgNodeStates[u]; ok {
							cur.lastExpireAlert = time.Now()
						}
						tgStateMu.Unlock()
					}(uuid, msg)
				}
			}
		}
	}
}
