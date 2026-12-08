package backend

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var slotPortRegex = regexp.MustCompile(`1000[1-9]|100[1-9][0-9]`)

type googleSlotWorkerConfig struct {
	SlotID    int    `json:"slotId"`
	ProfileID string `json:"profileId"`
	DebugPort int    `json:"debugPort"`
	ProxyPort int    `json:"proxyPort"`
}

func resolveNodeBinaryPath() string {
	if p, err := exec.LookPath("node"); err == nil && p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	candidates := []string{
		"/opt/homebrew/bin/node",
		"/usr/local/bin/node",
	}
	if home != "" {
		matches, _ := filepath.Glob(filepath.Join(home, ".nvm/versions/node/*/bin/node"))
		for i := len(matches) - 1; i >= 0; i-- {
			candidates = append(candidates, matches[i])
		}
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return "node"
}

func (a *App) GoogleAccountStopTask() (GoogleAccountTaskState, error) {
	googleAccountTaskMu.Lock()
	cancel := googleAccountTaskCancel
	if googleAccountTaskState.Running {
		googleAccountTaskState.CurrentMessage = "正在停止任务..."
	}
	googleAccountTaskMu.Unlock()

	if cancel != nil {
		cancel()
		appendGoogleAccountLog("[TASK] 🛑 已请求停止当前批量任务")
	}
	return getGoogleAccountTaskSnapshot(), nil
}

func (a *App) discoverScreeningSlots(ctx context.Context) ([]googleSlotWorkerConfig, error) {
	if a.browserMgr == nil {
		return nil, fmt.Errorf("实例管理器未初始化")
	}
	profiles := a.browserMgr.List()
	var slots []googleSlotWorkerConfig

	for _, p := range profiles {
		nameLower := strings.ToLower(p.ProfileName)
		if strings.Contains(nameLower, "slot-") || strings.Contains(nameLower, "dataimpulse") {
			port := 0
			if m := slotPortRegex.FindString(p.ProfileName); m != "" {
				port, _ = strconv.Atoi(m)
			} else if m := slotPortRegex.FindString(p.ProxyConfig); m != "" {
				port, _ = strconv.Atoi(m)
			}
			slots = append(slots, googleSlotWorkerConfig{
				SlotID:    len(slots) + 1,
				ProfileID: p.ProfileId,
				DebugPort: p.DebugPort,
				ProxyPort: port,
			})
		}
	}

	// Fallback: if no Slot-* profile exists, use any running profile
	if len(slots) == 0 {
		for _, p := range profiles {
			if p.Running && p.DebugPort > 0 {
				slots = append(slots, googleSlotWorkerConfig{
					SlotID:    len(slots) + 1,
					ProfileID: p.ProfileId,
					DebugPort: p.DebugPort,
					ProxyPort: 0,
				})
			}
		}
	}

	if len(slots) == 0 {
		return nil, fmt.Errorf("未找到可用的筛查槽位实例（请确保存在 Slot-01~05 实例或至少启动一个浏览器实例）")
	}

	var readySlots []googleSlotWorkerConfig
	for _, s := range slots {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		prof, err := a.BrowserInstanceStart(s.ProfileID)
		if err != nil || prof == nil || prof.DebugPort <= 0 {
			appendGoogleAccountLog(fmt.Sprintf("[SLOT] ⚠️ 启动槽位实例 %s 失败: %v", s.ProfileID, err))
			continue
		}
		s.DebugPort = prof.DebugPort
		readySlots = append(readySlots, s)
	}

	if len(readySlots) == 0 {
		return nil, fmt.Errorf("所有筛查槽位实例启动失败")
	}
	return readySlots, nil
}

func rotateSlotExitIP(ctx context.Context, slot googleSlotWorkerConfig) string {
	if slot.ProxyPort > 0 {
		rotateURL := fmt.Sprintf("https://gw.dataimpulse.com:777/api/rotate_ip?port=%d", slot.ProxyPort)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rotateURL, nil)
		if err == nil {
			client := &http.Client{Timeout: 10 * time.Second}
			if resp, err := client.Do(req); err == nil {
				body, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				var parsed struct {
					IP string `json:"ip"`
				}
				_ = json.Unmarshal(body, &parsed)
				// Flush Chromium NetworkService utility process to drop pooled HTTP/2 connections
				if slot.ProfileID != "" {
					pattern := fmt.Sprintf("%s.*network.mojom.NetworkService", slot.ProfileID)
					_ = exec.CommandContext(ctx, "pkill", "-9", "-f", pattern).Run()
					time.Sleep(1100 * time.Millisecond)
				}
				if parsed.IP != "" {
					return parsed.IP
				}
			}
		}
	}
	return ""
}

// GoogleAccountStartBatchCheck 启动 1号1IP 批量低价值筛查任务
func (a *App) GoogleAccountStartBatchCheck(accountIds []string) (GoogleAccountTaskState, error) {
	// First load state outside googleAccountTaskMu to avoid recursive lock deadlock
	state, err := a.GoogleAccountGetState()
	if err != nil {
		return getGoogleAccountTaskSnapshot(), err
	}

	idSet := make(map[string]bool, len(accountIds))
	for _, id := range accountIds {
		if t := strings.TrimSpace(id); t != "" {
			idSet[t] = true
		}
	}

	var targets []GoogleAccount
	for _, acc := range state.Accounts {
		if len(idSet) > 0 {
			if idSet[acc.AccountId] {
				targets = append(targets, acc)
			}
		} else if acc.Status == "untested" || acc.Status == "error" {
			targets = append(targets, acc)
		}
	}

	if len(targets) == 0 {
		return getGoogleAccountTaskSnapshot(), fmt.Errorf("没有需要筛查的账号（请先勾选账号或导入未检测账号）")
	}

	googleAccountTaskMu.Lock()
	if googleAccountTaskState.Running {
		googleAccountTaskMu.Unlock()
		return getGoogleAccountTaskSnapshot(), fmt.Errorf("当前已有批量任务正在运行，请先等待完成或点击停止")
	}

	ctx, cancel := context.WithCancel(context.Background())
	googleAccountTaskCancel = cancel
	googleAccountTaskState.Running = true
	googleAccountTaskState.TaskType = "check"
	googleAccountTaskState.Total = len(targets)
	googleAccountTaskState.Completed = 0
	googleAccountTaskState.CurrentMessage = fmt.Sprintf("正在准备 1号1IP 筛查 (%d 个账号)...", len(targets))
	googleAccountTaskMu.Unlock()

	appendGoogleAccountLog(fmt.Sprintf("[CHECK] 🚀 开始批量筛查 %d 个 Google 账号（严格执行 1个邮箱=1次IP轮换）...", len(targets)))

	go func() {
		defer func() {
			googleAccountTaskMu.Lock()
			googleAccountTaskState.Running = false
			googleAccountTaskCancel = nil
			if ctx.Err() != nil {
				googleAccountTaskState.CurrentMessage = fmt.Sprintf("筛查已停止 (%d/%d)", googleAccountTaskState.Completed, googleAccountTaskState.Total)
			} else {
				googleAccountTaskState.CurrentMessage = fmt.Sprintf("筛查已完成 (%d/%d)", googleAccountTaskState.Completed, googleAccountTaskState.Total)
			}
			googleAccountTaskMu.Unlock()
		}()

		slots, err := a.discoverScreeningSlots(ctx)
		if err != nil {
			appendGoogleAccountLog(fmt.Sprintf("[CHECK] ❌ %v", err))
			return
		}
		appendGoogleAccountLog(fmt.Sprintf("[CHECK] 已就绪 %d 个并发筛查槽位实例", len(slots)))

		queueCh := make(chan GoogleAccount, len(targets))
		for _, item := range targets {
			queueCh <- item
		}
		close(queueCh)

		var completedCount int32
		var wg sync.WaitGroup

		for idx, slot := range slots {
			wg.Add(1)
			go func(workerIdx int, sl googleSlotWorkerConfig) {
				defer wg.Done()
				time.Sleep(time.Duration(workerIdx*800) * time.Millisecond)

				for acc := range queueCh {
					if ctx.Err() != nil {
						return
					}

					_, _ = a.db.GetConn().Exec(`UPDATE google_accounts SET status = 'checking', updated_at = ? WHERE account_id = ?`,
						time.Now().Format(time.RFC3339), acc.AccountId)

					var finalStatus, finalReason, exitIP string
					for retry := 0; retry < 3; retry++ {
						if ctx.Err() != nil {
							return
						}
						// Strict 1-email-1-IP rotation before EVERY check
						exitIP = rotateSlotExitIP(ctx, sl)
						status, reason, err := runCDPAccountAction(ctx, sl.DebugPort, "check", acc)
						if err == nil && status != "ip_captcha" && status != "timeout" && status != "error" {
							finalStatus = status
							finalReason = reason
							break
						}
						finalStatus = status
						finalReason = reason
						if err != nil && finalReason == "" {
							finalReason = err.Error()
						}
						appendGoogleAccountLog(fmt.Sprintf("[Slot-%02d] ⚠️ %s -> %s (%s)，正在轮换新 IP 重试 (%d/3)...",
							sl.SlotID, acc.Email, finalStatus, finalReason, retry+1))
					}

					if finalStatus == "" || finalStatus == "timeout" || finalStatus == "ip_captcha" {
						finalStatus = "error"
					}

					nowStr := time.Now().Format(time.RFC3339)
					_, _ = a.db.GetConn().Exec(`
						UPDATE google_accounts
						SET status = ?, status_reason = ?, last_ip = ?, last_checked_at = ?, updated_at = ?
						WHERE account_id = ?`,
						finalStatus, finalReason, exitIP, nowStr, nowStr, acc.AccountId,
					)

					done := int(atomic.AddInt32(&completedCount, 1))
					googleAccountTaskMu.Lock()
					googleAccountTaskState.Completed = done
					googleAccountTaskState.CurrentMessage = fmt.Sprintf("[%d/%d] %s -> %s", done, len(targets), acc.Email, finalStatus)
					googleAccountTaskMu.Unlock()

					appendGoogleAccountLog(fmt.Sprintf("[%d/%d] [Slot-%02d] %s -> %s (%s) [IP: %s]",
						done, len(targets), sl.SlotID, acc.Email, finalStatus, finalReason, exitIP))
				}
			}(idx, slot)
		}

		wg.Wait()
		appendGoogleAccountLog(fmt.Sprintf("[CHECK] ✅ 批量筛查任务结束，共处理 %d 个账号", atomic.LoadInt32(&completedCount)))
	}()

	return getGoogleAccountTaskSnapshot(), nil
}

// GoogleAccountStartLogin 启动并发自动登录并绑定指纹环境任务 (支持单号或批量 邮箱|密码|TOTP)
func (a *App) GoogleAccountStartLogin(accountIds []string, proxyId string, concurrency int) (GoogleAccountTaskState, error) {
	// First load state outside googleAccountTaskMu to avoid recursive lock deadlock
	state, err := a.GoogleAccountGetState()
	if err != nil {
		return getGoogleAccountTaskSnapshot(), err
	}

	idSet := make(map[string]bool, len(accountIds))
	for _, id := range accountIds {
		if t := strings.TrimSpace(id); t != "" {
			idSet[t] = true
		}
	}

	var targets []GoogleAccount
	for _, acc := range state.Accounts {
		if idSet[acc.AccountId] {
			targets = append(targets, acc)
		}
	}

	if len(targets) == 0 {
		return getGoogleAccountTaskSnapshot(), fmt.Errorf("请先选择要自动登录的谷歌账号")
	}

	workerCount := concurrency
	if workerCount <= 0 {
		workerCount = 3
	}
	if workerCount > 10 {
		workerCount = 10
	}
	if workerCount > len(targets) {
		workerCount = len(targets)
	}

	googleAccountTaskMu.Lock()
	if googleAccountTaskState.Running {
		googleAccountTaskMu.Unlock()
		return getGoogleAccountTaskSnapshot(), fmt.Errorf("当前已有任务正在运行，请先等待完成或点击停止")
	}

	ctx, cancel := context.WithCancel(context.Background())
	googleAccountTaskCancel = cancel
	googleAccountTaskState.Running = true
	googleAccountTaskState.TaskType = "login"
	googleAccountTaskState.Total = len(targets)
	googleAccountTaskState.Completed = 0
	googleAccountTaskState.CurrentMessage = fmt.Sprintf("准备并发自动登录 %d 个账号 (并发数: %d)...", len(targets), workerCount)
	googleAccountTaskMu.Unlock()

	appendGoogleAccountLog(fmt.Sprintf("[LOGIN] 🚀 开始自动登录任务 (%d 个账号, 并发数: %d)...", len(targets), workerCount))

	go func() {
		defer func() {
			googleAccountTaskMu.Lock()
			googleAccountTaskState.Running = false
			googleAccountTaskCancel = nil
			if ctx.Err() != nil {
				googleAccountTaskState.CurrentMessage = fmt.Sprintf("自动登录已停止 (%d/%d)", googleAccountTaskState.Completed, googleAccountTaskState.Total)
			} else {
				googleAccountTaskState.CurrentMessage = fmt.Sprintf("自动登录已完成 (%d/%d)", googleAccountTaskState.Completed, googleAccountTaskState.Total)
			}
			googleAccountTaskMu.Unlock()
		}()

		queueCh := make(chan GoogleAccount, len(targets))
		for _, acc := range targets {
			queueCh <- acc
		}
		close(queueCh)

		var completedCount int32
		var launchMu sync.Mutex
		var wg sync.WaitGroup

		for w := 0; w < workerCount; w++ {
			wg.Add(1)
			go func(workerIdx int) {
				defer wg.Done()
				if workerIdx > 0 {
					select {
					case <-ctx.Done():
						return
					case <-time.After(time.Duration(workerIdx*700) * time.Millisecond):
					}
				}

				for acc := range queueCh {
					if ctx.Err() != nil {
						return
					}

					_, _ = a.db.GetConn().Exec(`UPDATE google_accounts SET status = 'logging_in', updated_at = ? WHERE account_id = ?`,
						time.Now().Format(time.RFC3339), acc.AccountId)

					// Serialize profile creation & browser start to avoid port/profile race conditions, then run CDP login in parallel
					launchMu.Lock()
					profile, err := a.ensureGoogleAccountProfile(acc, proxyId)
					var startedProfile *BrowserProfile
					if err == nil && profile != nil {
						_, _ = a.db.GetConn().Exec(`UPDATE google_accounts SET profile_id = ?, updated_at = ? WHERE account_id = ?`,
							profile.ProfileId, time.Now().Format(time.RFC3339), acc.AccountId)
						startedProfile, err = a.BrowserInstanceStart(profile.ProfileId)
						if err == nil && workerCount > 1 {
							time.Sleep(500 * time.Millisecond)
						}
					}
					launchMu.Unlock()

					if err != nil || profile == nil || startedProfile == nil || startedProfile.DebugPort <= 0 {
						errMsg := fmt.Sprintf("创建/启动浏览器实例失败: %v", err)
						appendGoogleAccountLog(fmt.Sprintf("[LOGIN] [W%d] ❌ [%s] %s", workerIdx+1, acc.Email, errMsg))
						_, _ = a.db.GetConn().Exec(`UPDATE google_accounts SET status = 'error', status_reason = ?, updated_at = ? WHERE account_id = ?`,
							errMsg, time.Now().Format(time.RFC3339), acc.AccountId)
						done := int(atomic.AddInt32(&completedCount, 1))
						googleAccountTaskMu.Lock()
						googleAccountTaskState.Completed = done
						googleAccountTaskState.CurrentMessage = fmt.Sprintf("[%d/%d] (并发:%d) %s -> error", done, len(targets), workerCount, acc.Email)
						googleAccountTaskMu.Unlock()
						continue
					}

					// Only steal window focus when running single-threaded
					if workerCount == 1 {
						_, _ = a.BrowserInstanceFocus(profile.ProfileId)
					}

					appendGoogleAccountLog(fmt.Sprintf("[LOGIN] [W%d] 🌐 [%s] 实例已启动 (port=%d)，开始执行登录与 2FA 验证流程...", workerIdx+1, acc.Email, startedProfile.DebugPort))
					status, reason, runErr := runCDPAccountAction(ctx, startedProfile.DebugPort, "login", acc)
					if runErr != nil && reason == "" {
						reason = runErr.Error()
					}
					if status == "" {
						status = "error"
					}

					nowStr := time.Now().Format(time.RFC3339)
					if status == "logged_in" {
						_, _ = a.db.GetConn().Exec(`
							UPDATE google_accounts
							SET status = 'logged_in', status_reason = ?, profile_id = ?, last_login_at = ?, updated_at = ?
							WHERE account_id = ?`,
							reason, profile.ProfileId, nowStr, nowStr, acc.AccountId,
						)
						_ = a.BrowserProfileBatchSetTags([]string{profile.ProfileId}, []string{"Google", "已登录"}, false)
						appendGoogleAccountLog(fmt.Sprintf("[LOGIN] [W%d] ✅ [%s] %s", workerIdx+1, acc.Email, reason))
					} else {
						_, _ = a.db.GetConn().Exec(`
							UPDATE google_accounts
							SET status = ?, status_reason = ?, profile_id = ?, updated_at = ?
							WHERE account_id = ?`,
							status, reason, profile.ProfileId, nowStr, acc.AccountId,
						)
						if status == "low_value" {
							_ = a.BrowserProfileBatchSetTags([]string{profile.ProfileId}, []string{"Google", "低价值"}, false)
						}
						appendGoogleAccountLog(fmt.Sprintf("[LOGIN] [W%d] ⚠️ [%s] 状态=%s (%s)", workerIdx+1, acc.Email, status, reason))
					}

					done := int(atomic.AddInt32(&completedCount, 1))
					googleAccountTaskMu.Lock()
					googleAccountTaskState.Completed = done
					googleAccountTaskState.CurrentMessage = fmt.Sprintf("[%d/%d] (并发:%d) %s -> %s", done, len(targets), workerCount, acc.Email, status)
					googleAccountTaskMu.Unlock()
				}
			}(w)
		}

		wg.Wait()
		appendGoogleAccountLog(fmt.Sprintf("[LOGIN] 🏁 并发自动登录任务结束，共处理 %d 个账号", atomic.LoadInt32(&completedCount)))
	}()

	return getGoogleAccountTaskSnapshot(), nil
}

// runCDPAccountAction 使用 Node 原生 CDP + TOTP 状态机对指定 debugPort 执行单号测活或全流程登录
func runCDPAccountAction(ctx context.Context, debugPort int, mode string, acc GoogleAccount) (string, string, error) {
	nodeBin := resolveNodeBinaryPath()
	payloadBytes, _ := json.Marshal(map[string]any{
		"debugPort":     debugPort,
		"mode":          mode,
		"email":         acc.Email,
		"password":      acc.Password,
		"totpSecret":    acc.TotpSecret,
		"recoveryEmail": acc.RecoveryEmail,
	})

	runCtx, cancel := context.WithTimeout(ctx, 110*time.Second)
	defer cancel()

	cmd := exec.CommandContext(runCtx, nodeBin, "-e", googleCDPWorkerScript, string(payloadBytes))
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "error", "", err
	}
	cmd.Stderr = cmd.Stdout

	if err := cmd.Start(); err != nil {
		return "error", "", err
	}

	var finalStatus, finalReason string
	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "LOG:") {
			appendGoogleAccountLog(strings.TrimPrefix(line, "LOG:"))
		} else if strings.HasPrefix(line, "RESULT:") {
			var res struct {
				Status string `json:"status"`
				Reason string `json:"reason"`
			}
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "RESULT:")), &res); err == nil {
				finalStatus = res.Status
				finalReason = res.Reason
			}
		}
	}

	waitErr := cmd.Wait()
	if finalStatus != "" {
		return finalStatus, finalReason, nil
	}
	if waitErr != nil {
		return "error", waitErr.Error(), waitErr
	}
	return "error", "未返回结果", nil
}

const googleCDPWorkerScript = `
const http = require('http');
const crypto = require('crypto');

const cfg = JSON.parse(process.argv[1] || '{}');
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const emitLog = (msg) => console.log('LOG:[' + (cfg.email || 'google') + '] ' + msg);
const emitResult = (status, reason) => console.log('RESULT:' + JSON.stringify({ status, reason }));

function base32Decode(raw) {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567';
  const cleaned = String(raw || '').toUpperCase().replace(/[^A-Z2-7]/g, '');
  let bits = 0, value = 0;
  const bytes = [];
  for (let i = 0; i < cleaned.length; i++) {
    const idx = alphabet.indexOf(cleaned[i]);
    if (idx < 0) continue;
    value = (value << 5) | idx;
    bits += 5;
    if (bits >= 8) {
      bytes.push((value >>> (bits - 8)) & 0xff);
      bits -= 8;
    }
  }
  return Buffer.from(bytes);
}

function getTotp(secret) {
  const key = base32Decode(secret);
  if (!key.length) return '';
  const counter = Math.floor(Date.now() / 1000 / 30);
  const msg = Buffer.alloc(8);
  msg.writeBigUInt64BE(BigInt(counter));
  const digest = crypto.createHmac('sha1', key).update(msg).digest();
  const offset = digest[19] & 0x0f;
  const code = (digest.readUInt32BE(offset) & 0x7fffffff) % 1000000;
  return String(code).padStart(6, '0');
}

async function ensureTotpFresh(secret) {
  if (!secret) return '';
  const rem = 30 - (Math.floor(Date.now() / 1000) % 30);
  if (rem <= 3) {
    emitLog('2FA 动态码即将刷新，等待 ' + (rem + 1) + ' 秒...');
    await sleep((rem + 1) * 1000);
  }
  return getTotp(secret);
}

function httpGetJson(url) {
  return new Promise((resolve, reject) => {
    const req = http.get(url, { timeout: 6000 }, (res) => {
      let data = '';
      res.on('data', (c) => (data += c));
      res.on('end', () => {
        try { resolve(JSON.parse(data)); } catch (e) { reject(e); }
      });
    });
    req.on('error', reject);
    req.on('timeout', () => { req.destroy(); reject(new Error('timeout')); });
  });
}

class CDP {
  constructor(port) {
    this.port = port;
    this.ws = null;
    this.id = 1;
    this.pending = new Map();
  }
  async connect() {
    let page = null;
    for (let retry = 0; retry < 15; retry++) {
      const list = await httpGetJson('http://127.0.0.1:' + this.port + '/json/list').catch(() => []);
      if (Array.isArray(list)) {
        page = list.find((t) => t.type === 'page' && !String(t.url || '').startsWith('devtools://'));
        if (page && page.webSocketDebuggerUrl) break;
      }
      await sleep(400);
    }
    if (!page || !page.webSocketDebuggerUrl) {
      throw new Error('未找到可用浏览器标签页 (debugPort=' + this.port + ')');
    }
    this.ws = new WebSocket(page.webSocketDebuggerUrl);
    await new Promise((resolve, reject) => {
      const t = setTimeout(() => reject(new Error('WS timeout')), 8000);
      this.ws.onopen = () => { clearTimeout(t); resolve(); };
      this.ws.onerror = (e) => { clearTimeout(t); reject(e); };
    });
    this.ws.onmessage = (ev) => {
      try {
        const msg = JSON.parse(ev.data);
        if (msg.id && this.pending.has(msg.id)) {
          const p = this.pending.get(msg.id);
          this.pending.delete(msg.id);
          clearTimeout(p.timer);
          if (msg.error) p.reject(new Error(msg.error.message));
          else p.resolve(msg.result);
        }
      } catch {}
    };
    await this.send('Page.enable');
    await this.send('Runtime.enable');
    await this.send('Network.enable');
  }
  send(method, params = {}, timeoutMs = 8000) {
    return new Promise((resolve, reject) => {
      if (!this.ws || this.ws.readyState !== WebSocket.OPEN) {
        return reject(new Error('WS not open'));
      }
      const id = this.id++;
      const timer = setTimeout(() => {
        this.pending.delete(id);
        reject(new Error('CDP timeout: ' + method));
      }, timeoutMs);
      this.pending.set(id, { resolve, reject, timer });
      this.ws.send(JSON.stringify({ id, method, params }));
    });
  }
  async eval(expr) {
    const r = await this.send('Runtime.evaluate', {
      expression: expr,
      returnByValue: true,
      awaitPromise: true,
    });
    return r && r.result ? r.result.value : undefined;
  }
  close() {
    try { if (this.ws) this.ws.close(); } catch {}
  }
}

async function runCheck(cdp) {
  const prefix = String(cfg.email || '').split('@')[0].trim();
  await cdp.send('Page.navigate', { url: 'about:blank' }).catch(() => {});
  await sleep(150);
  await cdp.send('Network.clearBrowserCookies').catch(() => {});
  await cdp.send('Network.clearBrowserCache').catch(() => {});
  await cdp.send('Page.navigate', { url: 'https://accounts.google.com/ServiceLogin?hl=zh-CN' });

  let loaded = false;
  for (let i = 0; i < 26; i++) {
    await sleep(350);
    const ok = await cdp.eval('Boolean(document.querySelector("#identifierId") && location.href.includes("/signin/identifier"))').catch(() => false);
    if (ok) { loaded = true; break; }
  }
  if (!loaded) {
    emitResult('timeout', '登录页加载超时');
    return;
  }

  await cdp.eval('(() => { const el = document.querySelector("#identifierId"); if (el) { el.blur(); el.focus(); } })()').catch(() => {});
  for (let i = 0; i < 15; i++) {
    await sleep(200);
    const ready = await cdp.eval('performance.getEntriesByType("resource").some(r => r.name.includes("browserinfo"))').catch(() => false);
    if (ready) break;
  }

  for (let attempt = 0; attempt < 20; attempt++) {
    if (attempt % 6 === 0) {
      await cdp.eval('(() => {' +
        'const el = document.querySelector("#identifierId");' +
        'const btn = document.querySelector("#identifierNext button");' +
        'if (el && btn && location.href.includes("/signin/identifier")) {' +
          'el.focus();' +
          'el.value = ' + JSON.stringify(prefix) + ';' +
          'el.dispatchEvent(new Event("input", { bubbles: true }));' +
          'btn.click();' +
        '}' +
      '})()').catch(() => {});
    }
    await sleep(450);
    const st = await cdp.eval('(() => {' +
      'const url = location.href;' +
      'const text = document.body ? document.body.innerText : "";' +
      'const captchaImg = document.querySelector("#captchaimg, img[src*=\\"Captcha\\"], input[name=\\"ca\\"], #ca");' +
      'const isIpTextCaptcha = Boolean(captchaImg && captchaImg.offsetParent !== null) || text.includes("输入您看到的字符") || text.includes("Type the text you hear or see");' +
      'return { url, text, isIpTextCaptcha };' +
    '})()').catch(() => ({}));

    if (st && st.isIpTextCaptcha) {
      emitResult('ip_captcha', '触发单IP频次字符验证码 (#captchaimg)');
      return;
    }
    if (st && st.url && !st.url.includes('/signin/identifier') && !st.url.includes('/ServiceLogin') && st.url !== 'about:blank') {
      if (st.url.includes('/challenge/recaptcha') || st.url.includes('sorter') || st.url.includes('captcha')) {
        emitResult('low_value', '触发 /challenge/recaptcha 图像人机验证');
      } else if (st.url.includes('/rejected') || st.url.includes('/disabled')) {
        emitResult('disabled', '账号已停用或被拒绝 (/rejected)');
      } else {
        emitResult('normal', '正常进入密码验证页 (/challenge/pwd)');
      }
      return;
    }
    if (st && st.text && (st.text.includes('找不到您的 Google 账号') || st.text.includes("Couldn’t find your Google Account") || st.text.includes('输入有效的电子邮件地址'))) {
      emitResult('not_found', '找不到该 Google 账号');
      return;
    }
  }
  emitResult('timeout', '提交邮箱等待响应超时');
}

async function runLogin(cdp) {
  const email = String(cfg.email || '').trim();
  const password = String(cfg.password || '').trim();
  const totpSecret = String(cfg.totpSecret || '').trim();
  const recoveryEmail = String(cfg.recoveryEmail || '').trim();

  const entryUrl = 'https://accounts.google.com/ServiceLogin?hl=zh-CN&continue=' + encodeURIComponent('https://myaccount.google.com/?hl=zh-CN');
  emitLog('正在打开 Google 登录页...');
  await cdp.send('Page.navigate', { url: entryUrl });
  await sleep(2500);

  let lastAction = '';
  let gdsCount = 0;
  for (let step = 0; step < 30; step++) {
    await sleep(1400);
    const st = await cdp.eval('(() => {' +
      'const url = location.href || "";' +
      'const body = document.body ? document.body.innerText : "";' +
      'const isVis = (el) => Boolean(el && (el.offsetWidth > 0 || el.offsetHeight > 0 || el.getClientRects().length > 0));' +
      'const captchaImg = document.querySelector("#captchaimg, img[src*=\\"Captcha\\"], input[name=\\"ca\\"], #ca");' +
      'const isIpCaptcha = isVis(captchaImg) || body.includes("输入您看到的字符") || body.includes("Type the text you hear or see");' +
      'const emailEl = document.querySelector("input#identifierId, input[name=\\"identifier\\"]");' +
      'const pwdEl = document.querySelector("input[type=\\"password\\"], input[name=\\"Passwd\\"]");' +
      'const totpEl = document.querySelector("input#totpPin, input[name=\\"totpPin\\"], input[type=\\"tel\\"]");' +
      'const kpeEl = document.querySelector("input#knowledge-preregistered-email-response, input[name=\\"knowledgePreregisteredEmailResponse\\"]");' +
      'return {' +
        'url,' +
        'body,' +
        'isIpCaptcha,' +
        'hasEmail: isVis(emailEl),' +
        'hasPwd: isVis(pwdEl),' +
        'hasTotp: isVis(totpEl),' +
        'hasKpe: isVis(kpeEl)' +
      '};' +
    '})()').catch(() => null);

    if (!st) continue;
    const { url, body } = st;

    // 1. Check already logged in on myaccount.google.com (parse hostname/pathname so query params like &next=accounts.google.com don't false-match)
    let parsedUrl = null;
    try { parsedUrl = new URL(url); } catch {}
    const host = parsedUrl ? parsedUrl.hostname : '';
    const pathname = parsedUrl ? parsedUrl.pathname : '';
    const isSelfiePrompt = pathname.includes('/verification/selfie') || body.includes('添加人脸视频') || body.includes('面部短视频') || body.includes('Add a face video');
    const isPostLoginInterstitial =
      host === 'gds.google.com' ||
      isSelfiePrompt ||
      pathname.includes('/interstitials') ||
      pathname.includes('/recoveryoptions') ||
      pathname.includes('/homeaddress') ||
      pathname.includes('/speedbump') ||
      pathname.includes('/passkey');
    if (host === 'myaccount.google.com' && !isPostLoginInterstitial && !pathname.startsWith('/intro')) {
      emitResult('logged_in', '登录成功，已绑定环境并保存会话');
      return;
    }

    // 2. Check captchas & rejections
    if (st.isIpCaptcha) {
      emitResult('ip_captcha', '触发单IP频次字符图形验证码 (#captchaimg)');
      return;
    }
    if (url.includes('/challenge/recaptcha') || url.includes('/challenge/ipp') || body.includes('证明您不是自动程序') || body.includes('not a robot')) {
      emitResult('low_value', '触发 /challenge/recaptcha 图像人机验证');
      return;
    }
    if (
      url.includes('signin/rejected') ||
      url.includes('/disabled/') ||
      body.includes('账号已被停用') ||
      body.includes('Account disabled') ||
      body.includes('Add 2-Step Verification') ||
      body.includes("We couldn’t verify it’s you") ||
      body.includes("We couldn't verify it's you") ||
      body.includes('无法验证您的身份')
    ) {
      emitResult('disabled', '触发 Google 安全拦截或账号已停用 (signin/rejected)');
      return;
    }
    if (body.includes('密码不正确') || body.includes('Wrong password')) {
      emitResult('error', '密码不正确');
      return;
    }

    // 3a. Selfie precollection prompt on myaccount.google.com (session already established; navigate straight to myaccount home)
    if (isSelfiePrompt) {
      emitLog('检测到人脸视频收集提示页 (/verification/selfie)，登录态已建立，直接跳过前往账号首页...');
      await cdp.send('Page.navigate', { url: 'https://myaccount.google.com/?hl=zh-CN' });
      await sleep(3000);
      continue;
    }

    // 3b. Dismiss gds.google.com / recoveryoptions / speedbump / passkey prompts
    if (
      isPostLoginInterstitial ||
      url.includes('gds.google.com') ||
      url.includes('recoveryoptions') ||
      url.includes('homeaddress') ||
      url.includes('speedbump') ||
      url.includes('passkey') ||
      body.includes('确保您始终都能登录') ||
      body.includes('设置住址') ||
      body.includes('创建通行密钥') ||
      body.includes('更快登录')
    ) {
      gdsCount = (typeof gdsCount === 'number' ? gdsCount : 0) + 1;
      if (gdsCount >= 3 && (host === 'gds.google.com' || host === 'myaccount.google.com')) {
        emitLog('已在登录后提示页建立会话，直接跳转 myaccount.google.com...');
        await cdp.send('Page.navigate', { url: 'https://myaccount.google.com/?hl=zh-CN' });
        await sleep(3000);
        continue;
      }
      emitLog('检测到登录后提示页，正在点击可见的【以后再说/跳过/取消】...');
      await cdp.eval('(() => {' +
        'const dismissTargets = ["跳过", "Skip", "以后再说", "Not now", "暂不", "不用了", "No thanks", "取消", "Cancel"];' +
        'const confirmTargets = ["我同意", "I agree", "继续", "Continue"];' +
        'const els = Array.from(document.querySelectorAll("button, a, [role=\\"button\\"], span, div"));' +
        'const clickMatch = (list) => {' +
          'for (const el of els) {' +
            'if (el.offsetWidth <= 0 || el.offsetHeight <= 0) continue;' +
            'const t = (el.innerText || "").trim();' +
            'if (!list.includes(t)) continue;' +
            'const clickable = el.closest("a[href], button, [role=\\"button\\"]") || el;' +
            'clickable.click();' +
            'return t;' +
          '}' +
          'return "";' +
        '};' +
        'return clickMatch(dismissTargets) || clickMatch(confirmTargets);' +
      '})()').catch(() => {});
      await sleep(2800);
      continue;
    }

    // 4. Account chooser
    const pickedChooser = await cdp.eval('((targetEmail) => {' +
      'const lower = targetEmail.toLowerCase();' +
      'const clean = lower.replace(/\\./g, "");' +
      'const items = Array.from(document.querySelectorAll("[data-identifier]"));' +
      'for (const it of items) {' +
        'const id = (it.getAttribute("data-identifier") || "").toLowerCase();' +
        'if (id === lower || id.replace(/\\./g, "") === clean) { it.click(); return "picked:" + id; }' +
      '}' +
      'if (items.length > 0 && !document.querySelector("input#identifierId")) {' +
        'const other = Array.from(document.querySelectorAll("li, div[role=\\"link\\"], div[role=\\"button\\"]")).find(el => /使用其他账号|Use another account/i.test(el.innerText || ""));' +
        'if (other) { other.click(); return "use_other"; }' +
      '}' +
      'return "";' +
    '})(' + JSON.stringify(email) + ')').catch(() => '');
    if (pickedChooser && lastAction !== pickedChooser) {
      lastAction = pickedChooser;
      emitLog('处理账号选择器: ' + pickedChooser);
      await sleep(2200);
      continue;
    }

    // 5. Confirmidentifier
    if (url.includes('confirmidentifier')) {
      emitLog('检测到 confirmidentifier，点击下一步...');
      await cdp.eval('(() => {' +
        'const btn = document.querySelector("#identifierNext button") || document.querySelector("#identifierNext");' +
        'if (btn) btn.click();' +
      '})()').catch(() => {});
      await sleep(2500);
      continue;
    }

    // 6. Identifier input (with browserinfo warmup!)
    if (st.hasEmail && !st.hasPwd) {
      emitLog('正在输入邮箱并点击下一步: ' + email);
      await cdp.eval('(() => { const el = document.querySelector("input#identifierId, input[name=\\"identifier\\"]"); if (el) { el.blur(); el.focus(); } })()').catch(() => {});
      for (let i = 0; i < 12; i++) {
        await sleep(200);
        const ready = await cdp.eval('performance.getEntriesByType("resource").some(r => r.name.includes("browserinfo"))').catch(() => false);
        if (ready) break;
      }
      await cdp.eval('((em) => {' +
        'const el = document.querySelector("input#identifierId, input[name=\\"identifier\\"]");' +
        'if (el) {' +
          'el.focus();' +
          'el.value = em;' +
          'el.dispatchEvent(new Event("input", { bubbles: true }));' +
          'el.dispatchEvent(new Event("change", { bubbles: true }));' +
          'const btn = document.querySelector("#identifierNext button") || document.querySelector("#identifierNext");' +
          'if (btn) btn.click();' +
        '}' +
      '})(' + JSON.stringify(email) + ')').catch(() => {});
      await sleep(2800);
      continue;
    }

    // 7. Password input
    if (st.hasPwd) {
      if (!password) {
        emitResult('normal', '已进入密码页 (账号正常，但未填写密码)');
        return;
      }
      emitLog('正在自动填入密码并提交...');
      await cdp.eval('((pw) => {' +
        'const el = document.querySelector("input[type=\\"password\\"], input[name=\\"Passwd\\"]");' +
        'if (el) {' +
          'el.focus();' +
          'el.value = pw;' +
          'el.dispatchEvent(new Event("input", { bubbles: true }));' +
          'el.dispatchEvent(new Event("change", { bubbles: true }));' +
          'const btn = document.querySelector("#passwordNext button") || document.querySelector("#passwordNext");' +
          'if (btn) btn.click();' +
        '}' +
      '})(' + JSON.stringify(password) + ')').catch(() => {});
      await sleep(3200);
      continue;
    }

    // 8. 2FA TOTP input
    if (st.hasTotp && (url.includes('challenge/totp') || body.includes('身份验证器') || body.includes('Authenticator') || body.includes('验证码'))) {
      const code = await ensureTotpFresh(totpSecret);
      if (!code) {
        emitResult('error', '需要 2FA 验证码，但该账号未配置 TOTP 密钥');
        return;
      }
      emitLog('正在自动填入 2FA 动态验证码: ' + code);
      await cdp.eval('((pin) => {' +
        'const el = document.querySelector("input#totpPin, input[name=\\"totpPin\\"], input[type=\\"tel\\"]");' +
        'if (el) {' +
          'el.focus();' +
          'el.value = pin;' +
          'el.dispatchEvent(new Event("input", { bubbles: true }));' +
          'el.dispatchEvent(new Event("change", { bubbles: true }));' +
          'const btn = document.querySelector("#totpNext button") || document.querySelector("#totpNext");' +
          'if (btn) btn.click();' +
        '}' +
      '})(' + JSON.stringify(code) + ')').catch(() => {});
      await sleep(3800);
      continue;
    }

    // 9. Switch challenge to Google Authenticator if on QR / DP / PK / AZ challenge
    if (!st.hasTotp && (body.includes('Google Authenticator') || body.includes('身份验证器'))) {
      emitLog('正在选择 Google 身份验证器验证方式...');
      await cdp.eval('(() => {' +
        'const els = Array.from(document.querySelectorAll("li, div[role=\\"link\\"], div[role=\\"button\\"], button, span"));' +
        'for (const el of els) {' +
          'if (el.offsetWidth <= 0 || el.offsetHeight <= 0) continue;' +
          'const t = (el.innerText || "").trim();' +
          'if (t.includes("Google Authenticator") || t.includes("身份验证器")) { el.click(); break; }' +
        '}' +
      '})()').catch(() => {});
      await sleep(2500);
      continue;
    }

    if (
      !st.hasTotp &&
      (url.includes('challenge/dp') || url.includes('challenge/az') || url.includes('challenge/pk') || body.includes('扫描二维码') || body.includes('使用您的通行密钥'))
    ) {
      emitLog('检测到推送/二维码/通行密钥验证，点击【试试其他方式】切换至 2FA 验证码...');
      await cdp.eval('(() => {' +
        'const els = Array.from(document.querySelectorAll("button, [role=\\"button\\"], span, a"));' +
        'for (const el of els) {' +
          'if (el.offsetWidth <= 0 || el.offsetHeight <= 0) continue;' +
          'const t = (el.innerText || "").trim();' +
          'if (t.includes("试试其他方式") || t.includes("尝试其他方式") || t.includes("Try another way")) { el.click(); break; }' +
        '}' +
      '})()').catch(() => {});
      await sleep(2500);
      continue;
    }

    // 10. Recovery Email
    if (body.includes('确认您的辅助邮箱') || body.includes('Confirm your recovery email')) {
      if (st.hasKpe && recoveryEmail) {
        emitLog('正在自动填入辅助邮箱: ' + recoveryEmail);
        await cdp.eval('((rec) => {' +
          'const el = document.querySelector("input#knowledge-preregistered-email-response, input[name=\\"knowledgePreregisteredEmailResponse\\"]");' +
          'if (el) {' +
            'el.focus(); el.value = rec;' +
            'el.dispatchEvent(new Event("input", { bubbles: true }));' +
            'const btn = document.querySelector("#next button") || document.querySelector("button[type=\\"button\\"]");' +
            'if (btn) btn.click();' +
          '}' +
        '})(' + JSON.stringify(recoveryEmail) + ')').catch(() => {});
        await sleep(3200);
        continue;
      }
      await cdp.eval('(() => {' +
        'const els = Array.from(document.querySelectorAll("li, div[role=\\"link\\"], div[role=\\"button\\"], span"));' +
        'for (const el of els) {' +
          'if (el.offsetWidth <= 0 || el.offsetHeight <= 0) continue;' +
          'const t = (el.innerText || "").trim();' +
          'if (t.includes("确认您的辅助邮箱") || t.includes("Confirm your recovery email")) { el.click(); break; }' +
        '}' +
      '})()').catch(() => {});
      await sleep(2500);
      continue;
    }
  }

  const finalUrl = await cdp.eval('location.href').catch(() => '');
  if (finalUrl.includes('myaccount.google.com') && !finalUrl.includes('accounts.google.com')) {
    emitResult('logged_in', '登录成功，已持久化会话');
  } else {
    emitResult('error', '登录超时，停留于: ' + String(finalUrl).split('?')[0]);
  }
}

(async () => {
  const cdp = new CDP(cfg.debugPort);
  try {
    await cdp.connect();
    if (cfg.mode === 'check') {
      await runCheck(cdp);
    } else {
      await runLogin(cdp);
    }
  } catch (e) {
    emitResult('error', e.message || String(e));
  } finally {
    cdp.close();
    process.exit(0);
  }
})();
`
