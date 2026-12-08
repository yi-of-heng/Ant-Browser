package backend

import (
	"crypto/hmac"
	"crypto/sha1"
	"database/sql"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"ant-chrome/backend/internal/automation"
	"ant-chrome/backend/internal/browser"
	"github.com/google/uuid"
)

type GoogleAccount struct {
	AccountId        string   `json:"accountId"`
	Email            string   `json:"email"`
	Password         string   `json:"password"`
	TotpSecret       string   `json:"totpSecret"`
	RecoveryEmail    string   `json:"recoveryEmail"`
	Status           string   `json:"status"`
	StatusReason     string   `json:"statusReason"`
	ProfileId        string   `json:"profileId"`
	ProfileName      string   `json:"profileName"`
	ProfileRunning   bool     `json:"profileRunning"`
	ProfileDebugPort int      `json:"profileDebugPort"`
	ProxyId          string   `json:"proxyId"`
	LastIp           string   `json:"lastIp"`
	LastCheckedAt    string   `json:"lastCheckedAt"`
	LastLoginAt      string   `json:"lastLoginAt"`
	Notes            string   `json:"notes"`
	Tags             []string `json:"tags"`
	TotpNow          string   `json:"totpNow"`
	TotpRemainingSec int      `json:"totpRemainingSec"`
	CreatedAt        string   `json:"createdAt"`
	UpdatedAt        string   `json:"updatedAt"`
}

type GoogleAccountSummary struct {
	Total    int `json:"total"`
	Untested int `json:"untested"`
	Normal   int `json:"normal"`
	LoggedIn int `json:"loggedIn"`
	LowValue int `json:"lowValue"`
	Disabled int `json:"disabled"`
	NotFound int `json:"notFound"`
	Error    int `json:"error"`
}

type GoogleAccountTaskState struct {
	Running        bool     `json:"running"`
	TaskType       string   `json:"taskType"`
	Total          int      `json:"total"`
	Completed      int      `json:"completed"`
	CurrentMessage string   `json:"currentMessage"`
	Logs           []string `json:"logs"`
}

type GoogleAccountStateResponse struct {
	Accounts         []GoogleAccount        `json:"accounts"`
	Summary          GoogleAccountSummary   `json:"summary"`
	Task             GoogleAccountTaskState `json:"task"`
	TotpRemainingSec int                    `json:"totpRemainingSec"`
}

type GoogleAccountImportResult struct {
	Added   int `json:"added"`
	Updated int `json:"updated"`
	Total   int `json:"total"`
}

type GoogleAccountSaveInput struct {
	AccountId     string   `json:"accountId"`
	Email         string   `json:"email"`
	Password      string   `json:"password"`
	TotpSecret    string   `json:"totpSecret"`
	RecoveryEmail string   `json:"recoveryEmail"`
	Status        string   `json:"status"`
	StatusReason  string   `json:"statusReason"`
	ProfileId     string   `json:"profileId"`
	ProxyId       string   `json:"proxyId"`
	Notes         string   `json:"notes"`
	Tags          []string `json:"tags"`
}

var (
	googleAccountTaskMu     sync.Mutex
	googleAccountTaskCancel func()
	googleAccountTaskState  = GoogleAccountTaskState{
		Logs: []string{
			fmt.Sprintf("[%s] [SYSTEM] Google 账号管理与自动化中心已就绪", time.Now().Format("15:04:05")),
		},
	}
	googleAccountSeedOnce sync.Once
	base32CleanRegex      = regexp.MustCompile(`[^A-Za-z2-7]`)
	base32ValidRegex      = regexp.MustCompile(`^[A-Za-z2-7]+=*$`)
	whitespaceSplitRegex  = regexp.MustCompile(`\s+`)
)

func appendGoogleAccountLog(msg string) {
	line := fmt.Sprintf("[%s] %s", time.Now().Format("15:04:05"), msg)
	googleAccountTaskMu.Lock()
	defer googleAccountTaskMu.Unlock()
	googleAccountTaskState.Logs = append(googleAccountTaskState.Logs, line)
	if len(googleAccountTaskState.Logs) > 300 {
		googleAccountTaskState.Logs = googleAccountTaskState.Logs[len(googleAccountTaskState.Logs)-300:]
	}
}

func getGoogleAccountTaskSnapshot() GoogleAccountTaskState {
	googleAccountTaskMu.Lock()
	defer googleAccountTaskMu.Unlock()
	logsCopy := make([]string, len(googleAccountTaskState.Logs))
	copy(logsCopy, googleAccountTaskState.Logs)
	st := googleAccountTaskState
	st.Logs = logsCopy
	return st
}

// ComputeGoogleTOTP 计算 RFC 6238 6位动态验证码及当前 30s 窗口剩余秒数
func ComputeGoogleTOTP(rawSecret string, now time.Time) (string, int) {
	rem := 30 - int(now.Unix()%30)
	cleaned := strings.ToUpper(base32CleanRegex.ReplaceAllString(strings.TrimSpace(rawSecret), ""))
	if cleaned == "" {
		return "", rem
	}
	if pad := len(cleaned) % 8; pad != 0 {
		cleaned += strings.Repeat("=", 8-pad)
	}
	key, err := base32.StdEncoding.DecodeString(cleaned)
	if err != nil || len(key) == 0 {
		return "", rem
	}
	counter := uint64(now.Unix() / 30)
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	mac := hmac.New(sha1.New, key)
	_, _ = mac.Write(msg[:])
	digest := mac.Sum(nil)
	if len(digest) < 20 {
		return "", rem
	}
	offset := digest[19] & 0x0f
	code := (binary.BigEndian.Uint32(digest[offset:offset+4]) & 0x7fffffff) % 1000000
	return fmt.Sprintf("%06d", code), rem
}

func normalizeGoogleEmail(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "@") {
		return s + "@gmail.com"
	}
	return s
}

// ParseGoogleAccountLine 支持多种分隔符解析: 邮箱|密码|TOTP密钥|辅助邮箱 或 仅邮箱/前缀
func ParseGoogleAccountLine(line string) (email, password, totpSecret, recoveryEmail string, ok bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return "", "", "", "", false
	}

	var parts []string
	switch {
	case strings.Contains(trimmed, "----"):
		parts = splitAndTrim(trimmed, "----")
	case strings.Contains(trimmed, "—"):
		parts = splitAndTrim(trimmed, "—")
	case strings.Contains(trimmed, "|"):
		parts = splitAndTrim(trimmed, "|")
	case strings.Contains(trimmed, "\t"):
		parts = splitAndTrim(trimmed, "\t")
	case strings.Contains(trimmed, ","):
		parts = splitAndTrim(trimmed, ",")
	default:
		for _, p := range whitespaceSplitRegex.Split(trimmed, -1) {
			if p = strings.TrimSpace(p); p != "" {
				parts = append(parts, p)
			}
		}
	}

	if len(parts) == 0 {
		return "", "", "", "", false
	}

	if len(parts) == 1 {
		email = normalizeGoogleEmail(parts[0])
		return email, "", "", "", email != ""
	}

	var rest []string
	if strings.Contains(parts[0], "@") {
		email = normalizeGoogleEmail(parts[0])
		password = parts[1]
		rest = parts[2:]
	} else if len(parts) >= 3 && strings.Contains(parts[1], "@") {
		email = normalizeGoogleEmail(parts[1])
		password = parts[2]
		rest = parts[3:]
	} else {
		email = normalizeGoogleEmail(parts[0])
		password = parts[1]
		rest = parts[2:]
	}

	for _, token := range rest {
		clean := strings.ReplaceAll(token, " ", "")
		lower := strings.ToLower(token)
		if strings.Contains(token, "@") && !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") && !strings.HasPrefix(lower, "socks") {
			if !strings.EqualFold(token, email) && recoveryEmail == "" {
				recoveryEmail = strings.TrimSpace(token)
			}
		} else if len(clean) >= 12 && base32ValidRegex.MatchString(clean) && totpSecret == "" {
			totpSecret = strings.ToUpper(base32CleanRegex.ReplaceAllString(clean, ""))
		}
	}

	return email, password, totpSecret, recoveryEmail, email != ""
}

func splitAndTrim(s, sep string) []string {
	raw := strings.Split(s, sep)
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if t := strings.TrimSpace(item); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func (a *App) ensureBuiltinGoogleScriptsInstalled() {
	if a == nil {
		return
	}
	store := a.automationScriptStore()
	for _, scriptID := range []string{automation.GoogleAccountLoginScriptID, automation.GoogleAccountCheckScriptID} {
		if _, err := store.Get(scriptID); err == nil {
			continue
		}
		bundle, err := automation.ImportBuiltinBundleFromSource(automation.ScriptSource{
			Type: "builtin",
			Path: scriptID,
		})
		if err == nil {
			_, _ = a.saveImportedAutomationBundle(bundle)
		}
	}
}

func (a *App) autoSeedGoogleAccountsIfNeeded() {
	if a == nil || a.db == nil {
		return
	}
	googleAccountSeedOnce.Do(func() {
		a.ensureBuiltinGoogleScriptsInstalled()

		var count int
		if err := a.db.GetConn().QueryRow(`SELECT COUNT(1) FROM google_accounts`).Scan(&count); err != nil || count > 0 {
			return
		}

		defaultInventoryPath := "/Users/libai/Documents/账号信息啥的/gmail商品库.txt"
		if _, err := os.Stat(defaultInventoryPath); err == nil {
			res, err := a.GoogleAccountImportFromFile(defaultInventoryPath)
			if err == nil && res.Total > 0 {
				appendGoogleAccountLog(fmt.Sprintf("[AUTO-SEED] 已自动载入本地谷歌商品库 (%d 个账号) 并同步历史检测结果", res.Total))
			}
		}
	})
}

func (a *App) GoogleAccountGetState() (GoogleAccountStateResponse, error) {
	a.autoSeedGoogleAccountsIfNeeded()
	now := time.Now()
	rem := 30 - int(now.Unix()%30)
	resp := GoogleAccountStateResponse{
		Accounts:         []GoogleAccount{},
		Task:             getGoogleAccountTaskSnapshot(),
		TotpRemainingSec: rem,
	}
	if a == nil || a.db == nil {
		return resp, fmt.Errorf("数据库未初始化")
	}

	profilesByID := make(map[string]browser.Profile)
	profilesByEmail := make(map[string]browser.Profile)
	if a.browserMgr != nil {
		for _, p := range a.browserMgr.List() {
			profilesByID[p.ProfileId] = p
			nameLower := strings.ToLower(strings.TrimSpace(p.ProfileName))
			if nameLower != "" {
				profilesByEmail[nameLower] = p
			}
		}
	}

	rows, err := a.db.GetConn().Query(`
		SELECT account_id, email, password, totp_secret, recovery_email,
		       status, status_reason, profile_id, proxy_id, last_ip,
		       last_checked_at, last_login_at, notes, tags, created_at, updated_at
		FROM google_accounts
		ORDER BY created_at ASC, email ASC`)
	if err != nil {
		return resp, fmt.Errorf("查询谷歌账号列表失败: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var acc GoogleAccount
		var tagsJSON string
		if err := rows.Scan(
			&acc.AccountId,
			&acc.Email,
			&acc.Password,
			&acc.TotpSecret,
			&acc.RecoveryEmail,
			&acc.Status,
			&acc.StatusReason,
			&acc.ProfileId,
			&acc.ProxyId,
			&acc.LastIp,
			&acc.LastCheckedAt,
			&acc.LastLoginAt,
			&acc.Notes,
			&tagsJSON,
			&acc.CreatedAt,
			&acc.UpdatedAt,
		); err != nil {
			continue
		}
		_ = json.Unmarshal([]byte(tagsJSON), &acc.Tags)
		if acc.Tags == nil {
			acc.Tags = []string{}
		}

		// Link profile if matching by ID or by email name
		if acc.ProfileId != "" {
			if p, ok := profilesByID[acc.ProfileId]; ok {
				acc.ProfileName = p.ProfileName
				acc.ProfileRunning = p.Running
				acc.ProfileDebugPort = p.DebugPort
			} else {
				acc.ProfileId = ""
			}
		}
		if acc.ProfileId == "" {
			if p, ok := profilesByEmail[strings.ToLower(acc.Email)]; ok {
				acc.ProfileId = p.ProfileId
				acc.ProfileName = p.ProfileName
				acc.ProfileRunning = p.Running
				acc.ProfileDebugPort = p.DebugPort
			}
		}

		acc.TotpNow, acc.TotpRemainingSec = ComputeGoogleTOTP(acc.TotpSecret, now)

		resp.Summary.Total++
		switch acc.Status {
		case "normal":
			resp.Summary.Normal++
		case "logged_in":
			resp.Summary.LoggedIn++
		case "low_value":
			resp.Summary.LowValue++
		case "disabled":
			resp.Summary.Disabled++
		case "not_found":
			resp.Summary.NotFound++
		case "error":
			resp.Summary.Error++
		default:
			resp.Summary.Untested++
		}

		resp.Accounts = append(resp.Accounts, acc)
	}

	return resp, nil
}

func (a *App) GoogleAccountImport(rawText string, defaultStatus string) (GoogleAccountImportResult, error) {
	var res GoogleAccountImportResult
	if a == nil || a.db == nil {
		return res, fmt.Errorf("数据库未初始化")
	}

	statusDefault := strings.TrimSpace(defaultStatus)
	if statusDefault == "" {
		statusDefault = "untested"
	}

	// Load pre-checked results if present so imported accounts automatically inherit known screening status
	knownCheckStatus := loadKnownEmailCheckResults()

	lines := strings.Split(strings.ReplaceAll(rawText, "\r\n", "\n"), "\n")
	nowStr := time.Now().Format(time.RFC3339)

	for _, line := range lines {
		email, password, totpSecret, recoveryEmail, ok := ParseGoogleAccountLine(line)
		if !ok || email == "" {
			continue
		}

		prefix := strings.Split(email, "@")[0]
		initialStatus := statusDefault
		initialReason := ""
		initialIp := ""
		initialCheckedAt := ""
		if known, exists := knownCheckStatus[strings.ToLower(prefix)]; exists && initialStatus == "untested" {
			initialStatus = known.status
			initialReason = known.reason
			initialIp = known.ip
			initialCheckedAt = nowStr
		}

		var existingID, existingPwd, existingTotp, existingRec, existingStatus, existingReason, existingIp, existingCheckedAt string
		err := a.db.GetConn().QueryRow(`
			SELECT account_id, password, totp_secret, recovery_email, status, status_reason, last_ip, last_checked_at
			FROM google_accounts WHERE lower(email) = lower(?)`, email).Scan(
			&existingID, &existingPwd, &existingTotp, &existingRec, &existingStatus, &existingReason, &existingIp, &existingCheckedAt,
		)

		if err == sql.ErrNoRows {
			newID := uuid.NewString()
			_, err = a.db.GetConn().Exec(`
				INSERT INTO google_accounts (
					account_id, email, password, totp_secret, recovery_email,
					status, status_reason, profile_id, proxy_id, last_ip,
					last_checked_at, last_login_at, notes, tags, created_at, updated_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, '', '', ?, ?, '', '', '[]', ?, ?)`,
				newID, email, password, totpSecret, recoveryEmail,
				initialStatus, initialReason, initialIp, initialCheckedAt, nowStr, nowStr,
			)
			if err == nil {
				res.Added++
			}
		} else if err == nil {
			if password == "" {
				password = existingPwd
			}
			if totpSecret == "" {
				totpSecret = existingTotp
			}
			if recoveryEmail == "" {
				recoveryEmail = existingRec
			}
			if existingStatus != "untested" && existingStatus != "" {
				initialStatus = existingStatus
				initialReason = existingReason
				initialIp = existingIp
				initialCheckedAt = existingCheckedAt
			}
			_, err = a.db.GetConn().Exec(`
				UPDATE google_accounts
				SET password = ?, totp_secret = ?, recovery_email = ?,
				    status = ?, status_reason = ?, last_ip = ?, last_checked_at = ?, updated_at = ?
				WHERE account_id = ?`,
				password, totpSecret, recoveryEmail,
				initialStatus, initialReason, initialIp, initialCheckedAt, nowStr, existingID,
			)
			if err == nil {
				res.Updated++
			}
		}
	}

	res.Total = res.Added + res.Updated
	appendGoogleAccountLog(fmt.Sprintf("[IMPORT] 导入完成: 新增 %d 个, 更新 %d 个", res.Added, res.Updated))
	return res, nil
}

type knownCheckItem struct {
	status string
	reason string
	ip     string
}

func loadKnownEmailCheckResults() map[string]knownCheckItem {
	out := make(map[string]knownCheckItem)
	jsonPath := "/Users/libai/.gemini/antigravity/scratch/google-orchestrator/email_check_results.json"
	data, err := os.ReadFile(jsonPath)
	if err != nil {
		return out
	}
	var records []struct {
		Prefix string `json:"prefix"`
		Status string `json:"status"`
		Url    string `json:"url"`
		Ip     string `json:"ip"`
	}
	if err := json.Unmarshal(data, &records); err != nil {
		return out
	}
	for _, r := range records {
		key := strings.ToLower(strings.TrimSpace(r.Prefix))
		if key == "" {
			continue
		}
		switch r.Status {
		case "NORMAL_PWD":
			out[key] = knownCheckItem{
				status: "normal",
				reason: "正常进入密码页 (/challenge/pwd)",
				ip:     r.Ip,
			}
		case "LOW_VALUE_CAPTCHA":
			out[key] = knownCheckItem{
				status: "low_value",
				reason: "触发 /challenge/recaptcha 图像人机验证",
				ip:     r.Ip,
			}
		case "REJECTED_OR_DISABLED":
			out[key] = knownCheckItem{
				status: "disabled",
				reason: "账号已停用或安全拒绝 (/rejected)",
				ip:     r.Ip,
			}
		case "NOT_FOUND":
			out[key] = knownCheckItem{
				status: "not_found",
				reason: "账号不存在",
				ip:     r.Ip,
			}
		}
	}
	return out
}

func (a *App) GoogleAccountImportFromFile(filePath string) (GoogleAccountImportResult, error) {
	target := strings.TrimSpace(filePath)
	if target == "" {
		target = "/Users/libai/Documents/账号信息啥的/gmail商品库.txt"
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return GoogleAccountImportResult{}, fmt.Errorf("读取文件失败 (%s): %w", target, err)
	}
	return a.GoogleAccountImport(string(data), "untested")
}

func (a *App) GoogleAccountSave(input GoogleAccountSaveInput) (GoogleAccount, error) {
	if a == nil || a.db == nil {
		return GoogleAccount{}, fmt.Errorf("数据库未初始化")
	}
	email := normalizeGoogleEmail(input.Email)
	if email == "" {
		return GoogleAccount{}, fmt.Errorf("邮箱不能为空")
	}
	totp := strings.ToUpper(base32CleanRegex.ReplaceAllString(strings.TrimSpace(input.TotpSecret), ""))
	status := strings.TrimSpace(input.Status)
	if status == "" {
		status = "untested"
	}
	tags := input.Tags
	if tags == nil {
		tags = []string{}
	}
	tagsBytes, _ := json.Marshal(tags)
	nowStr := time.Now().Format(time.RFC3339)

	accountID := strings.TrimSpace(input.AccountId)
	if accountID == "" {
		accountID = uuid.NewString()
		_, err := a.db.GetConn().Exec(`
			INSERT INTO google_accounts (
				account_id, email, password, totp_secret, recovery_email,
				status, status_reason, profile_id, proxy_id, last_ip,
				last_checked_at, last_login_at, notes, tags, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, '', '', '', ?, ?, ?, ?)`,
			accountID, email, strings.TrimSpace(input.Password), totp, strings.TrimSpace(input.RecoveryEmail),
			status, strings.TrimSpace(input.StatusReason), strings.TrimSpace(input.ProfileId), strings.TrimSpace(input.ProxyId),
			strings.TrimSpace(input.Notes), string(tagsBytes), nowStr, nowStr,
		)
		if err != nil {
			return GoogleAccount{}, fmt.Errorf("新增谷歌账号失败: %w", err)
		}
	} else {
		_, err := a.db.GetConn().Exec(`
			UPDATE google_accounts
			SET email = ?, password = ?, totp_secret = ?, recovery_email = ?,
			    status = ?, status_reason = ?, profile_id = ?, proxy_id = ?,
			    notes = ?, tags = ?, updated_at = ?
			WHERE account_id = ?`,
			email, strings.TrimSpace(input.Password), totp, strings.TrimSpace(input.RecoveryEmail),
			status, strings.TrimSpace(input.StatusReason), strings.TrimSpace(input.ProfileId), strings.TrimSpace(input.ProxyId),
			strings.TrimSpace(input.Notes), string(tagsBytes), nowStr, accountID,
		)
		if err != nil {
			return GoogleAccount{}, fmt.Errorf("更新谷歌账号失败: %w", err)
		}
	}

	state, err := a.GoogleAccountGetState()
	if err != nil {
		return GoogleAccount{}, err
	}
	for _, acc := range state.Accounts {
		if acc.AccountId == accountID {
			return acc, nil
		}
	}
	return GoogleAccount{}, fmt.Errorf("未找到保存后的谷歌账号")
}

func (a *App) GoogleAccountDelete(accountIds []string) (int, error) {
	if a == nil || a.db == nil {
		return 0, fmt.Errorf("数据库未初始化")
	}
	deleted := 0
	for _, id := range accountIds {
		trimmed := strings.TrimSpace(id)
		if trimmed == "" {
			continue
		}
		res, err := a.db.GetConn().Exec(`DELETE FROM google_accounts WHERE account_id = ?`, trimmed)
		if err == nil {
			if n, _ := res.RowsAffected(); n > 0 {
				deleted += int(n)
			}
		}
	}
	if deleted > 0 {
		appendGoogleAccountLog(fmt.Sprintf("[DELETE] 已删除 %d 个谷歌账号", deleted))
	}
	return deleted, nil
}

func (a *App) GoogleAccountExport(statusFilter string, format string) (string, error) {
	state, err := a.GoogleAccountGetState()
	if err != nil {
		return "", err
	}
	filter := strings.ToLower(strings.TrimSpace(statusFilter))
	fmtMode := strings.ToLower(strings.TrimSpace(format))

	var lines []string
	for _, acc := range state.Accounts {
		match := false
		switch filter {
		case "", "all":
			match = true
		case "normal_and_logged_in":
			match = acc.Status == "normal" || acc.Status == "logged_in"
		default:
			match = acc.Status == filter
		}
		if !match {
			continue
		}
		if fmtMode == "email" || fmtMode == "prefix" {
			if fmtMode == "prefix" {
				lines = append(lines, strings.Split(acc.Email, "@")[0])
			} else {
				lines = append(lines, acc.Email)
			}
			continue
		}
		parts := []string{acc.Email}
		if acc.Password != "" || acc.TotpSecret != "" {
			parts = append(parts, acc.Password)
		}
		if acc.TotpSecret != "" {
			parts = append(parts, acc.TotpSecret)
		}
		if acc.RecoveryEmail != "" {
			parts = append(parts, acc.RecoveryEmail)
		}
		lines = append(lines, strings.Join(parts, "|"))
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n"), nil
}

func (a *App) GoogleAccountBindProfile(accountId string, proxyId string) (GoogleAccount, error) {
	state, err := a.GoogleAccountGetState()
	if err != nil {
		return GoogleAccount{}, err
	}
	var target *GoogleAccount
	for i := range state.Accounts {
		if state.Accounts[i].AccountId == accountId {
			target = &state.Accounts[i]
			break
		}
	}
	if target == nil {
		return GoogleAccount{}, fmt.Errorf("未找到账号 %s", accountId)
	}

	profile, err := a.ensureGoogleAccountProfile(*target, proxyId)
	if err != nil {
		return GoogleAccount{}, err
	}

	_, _ = a.db.GetConn().Exec(`
		UPDATE google_accounts SET profile_id = ?, proxy_id = CASE WHEN ? != '' THEN ? ELSE proxy_id END, updated_at = ?
		WHERE account_id = ?`,
		profile.ProfileId, proxyId, proxyId, time.Now().Format(time.RFC3339), accountId,
	)

	updatedState, err := a.GoogleAccountGetState()
	if err != nil {
		return *target, nil
	}
	for _, item := range updatedState.Accounts {
		if item.AccountId == accountId {
			return item, nil
		}
	}
	return *target, nil
}

func (a *App) resolveDefaultGoogleProxyID() string {
	return "__direct__"
}

func (a *App) ensureGoogleAccountProfile(acc GoogleAccount, overrideProxyID string) (*browser.Profile, error) {
	if a.browserMgr == nil {
		return nil, fmt.Errorf("浏览器实例管理器未初始化")
	}

	proxyID := strings.TrimSpace(overrideProxyID)
	if proxyID == "" {
		proxyID = strings.TrimSpace(acc.ProxyId)
	}
	defaultProxyID := a.resolveDefaultGoogleProxyID()

	applyProxyUpdate := func(p browser.Profile, targetProxy string) (*browser.Profile, error) {
		if targetProxy == "" || p.ProxyId == targetProxy {
			pCopy := p
			return &pCopy, nil
		}
		nextProxyConfig := p.ProxyConfig
		if targetProxy == "__direct__" {
			nextProxyConfig = "direct://"
		} else {
			nextProxyConfig = ""
		}
		updated, err := a.browserMgr.Update(p.ProfileId, browser.ProfileInput{
			ProfileName:     p.ProfileName,
			UserDataDir:     p.UserDataDir,
			CoreId:          p.CoreId,
			FingerprintArgs: p.FingerprintArgs,
			ProxyId:         targetProxy,
			ProxyConfig:     nextProxyConfig,
			LaunchArgs:      p.LaunchArgs,
			Tags:            p.Tags,
			Keywords:        p.Keywords,
			GroupId:         p.GroupId,
		})
		if err == nil && updated != nil {
			return updated, nil
		}
		pCopy := p
		return &pCopy, nil
	}

	// 1. Check existing profileId
	if acc.ProfileId != "" {
		for _, p := range a.browserMgr.List() {
			if p.ProfileId == acc.ProfileId {
				return applyProxyUpdate(p, proxyID)
			}
		}
	}

	// 2. Check existing profile with ProfileName == Email
	for _, p := range a.browserMgr.List() {
		if strings.EqualFold(strings.TrimSpace(p.ProfileName), acc.Email) {
			return applyProxyUpdate(p, proxyID)
		}
	}

	// 3. Create new profile named after the email (defaults to __direct__ when no proxy override is specified)
	if proxyID == "" {
		proxyID = defaultProxyID
	}
	tags := []string{"Google"}
	if acc.Status == "logged_in" {
		tags = append(tags, "已登录")
	} else if acc.Status == "normal" {
		tags = append(tags, "正常号")
	}
	proxyConfig := ""
	if proxyID == "__direct__" {
		proxyConfig = "direct://"
	}
	created, err := a.browserMgr.Create(browser.ProfileInput{
		ProfileName: acc.Email,
		ProxyId:     proxyID,
		ProxyConfig: proxyConfig,
		Tags:        tags,
		Keywords:    []string{acc.Email, strings.Split(acc.Email, "@")[0]},
	})
	if err != nil {
		return nil, fmt.Errorf("自动创建浏览器实例失败: %w", err)
	}
	appendGoogleAccountLog(fmt.Sprintf("[PROFILE] 已为 %s 自动创建并绑定独立指纹环境 (%s, proxy=%s)", acc.Email, created.ProfileId, created.ProxyId))
	return created, nil
}
