package backend

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"fmt"
	"html"
	"html/template"
	"os"
	"path/filepath"
	"strings"

	"ant-chrome/backend/internal/logger"
)

const instanceHomeURL = "ant://home"

//go:embed instance_home.html
var instanceHomeHTML string

type instanceHomeView struct {
	Name       string
	Code       string
	ProfileID  string
	ProxyLabel string
	ProxyNode  string
	CoreLabel  string
	Tags       string
}

// BrowserInstanceOpenHome opens the profile's local information page in its
// browser. An already-running profile gets a new tab; a stopped one starts.
func (a *App) BrowserInstanceOpenHome(profileID string) (*BrowserProfile, error) {
	if strings.TrimSpace(profileID) == "" {
		return nil, fmt.Errorf("实例 ID 不能为空")
	}
	return a.browserInstanceStartInternal(profileID, nil, []string{instanceHomeURL}, true, true, false, "", "")
}

func instanceHomeCode(profile *BrowserProfile) string {
	if profile == nil {
		return "?"
	}
	if code := strings.TrimSpace(profile.LaunchCode); code != "" {
		return code
	}
	id := strings.TrimSpace(profile.ProfileId)
	if len(id) > 6 {
		return strings.ToUpper(id[len(id)-6:])
	}
	if id != "" {
		return strings.ToUpper(id)
	}
	return "?"
}

func instanceHomeProxyLabel(profile *BrowserProfile) string {
	if profile == nil {
		return "未设置"
	}
	if label := strings.TrimSpace(profile.ProxyBindName); label != "" {
		return label
	}
	if id := strings.TrimSpace(profile.ProxyId); id != "" {
		if strings.EqualFold(id, "__direct__") || strings.EqualFold(id, "direct") {
			return "直连"
		}
		return id
	}
	if config := strings.TrimSpace(profile.ProxyConfig); config != "" {
		if strings.EqualFold(config, "direct://") || strings.EqualFold(config, "direct") {
			return "直连"
		}
		return "自定义代理"
	}
	return "直连"
}

func (a *App) instanceHomeCoreLabel(profile *BrowserProfile) string {
	if profile == nil {
		return "默认内核"
	}
	id := strings.TrimSpace(profile.CoreId)
	if a != nil && a.config != nil {
		for _, core := range a.config.Browser.Cores {
			if core.CoreId == id && strings.TrimSpace(core.CoreName) != "" {
				return core.CoreName
			}
		}
	}
	if id == "" || strings.EqualFold(id, "default") {
		return "默认内核"
	}
	return id
}

func (a *App) ensureInstanceHomeURL(profile *BrowserProfile) (string, error) {
	if a == nil || profile == nil || strings.TrimSpace(profile.ProfileId) == "" {
		return "", fmt.Errorf("实例信息不可用")
	}
	pageDir := a.resolveAppPath(filepath.ToSlash(filepath.Join("data", "instance-home", safeFingerprintCheckProfilePath(profile.ProfileId))))
	if err := os.MkdirAll(pageDir, 0o755); err != nil {
		return "", err
	}
	view := instanceHomeView{
		Name:       strings.TrimSpace(profile.ProfileName),
		Code:       instanceHomeCode(profile),
		ProfileID:  profile.ProfileId,
		ProxyLabel: instanceHomeProxyLabel(profile),
		CoreLabel:  a.instanceHomeCoreLabel(profile),
		Tags:       strings.Join(profile.Tags, " · "),
	}
	proxyInfo := a.buildFingerprintCheckProxyContext(profile)
	if proxyInfo.Host != "" {
		view.ProxyNode = proxyInfo.Type + "://" + proxyInfo.Host
		if proxyInfo.Port != "" {
			view.ProxyNode += ":" + proxyInfo.Port
		}
	}
	if view.Name == "" {
		view.Name = "未命名实例"
	}
	tmpl, err := template.New("instance-home").Parse(instanceHomeHTML)
	if err != nil {
		return "", err
	}
	var page bytes.Buffer
	if err := tmpl.Execute(&page, view); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(pageDir, "index.html"), page.Bytes(), 0o644); err != nil {
		return "", err
	}
	icon := instanceHomeFavicon(profile.ProfileId, view.Code)
	if err := os.WriteFile(filepath.Join(pageDir, "icon.svg"), []byte(icon), 0o644); err != nil {
		return "", err
	}
	return fingerprintCheckPageFileURL(filepath.Join(pageDir, "index.html"), profile.ProfileId, false), nil
}

func instanceHomeFavicon(profileID, code string) string {
	palette := [...]string{"#1463d8", "#7c3aed", "#db2777", "#c2410c", "#0d9488", "#4f46e5", "#047857", "#9f1239"}
	hash := sha256.Sum256([]byte(profileID))
	color := palette[int(hash[0])%len(palette)]
	letters := []rune(strings.ToUpper(strings.TrimSpace(code)))
	if len(letters) > 2 {
		letters = letters[:2]
	}
	label := html.EscapeString(string(letters))
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 48 48"><rect width="48" height="48" rx="12" fill="%s"/><text x="24" y="31" fill="white" font-family="Arial,sans-serif" font-size="20" font-weight="700" text-anchor="middle">%s</text></svg>`, color, label)
}

func (a *App) resolveInstanceHomeStartURLs(profile *BrowserProfile, urls []string) []string {
	if len(urls) == 0 {
		return urls
	}
	out := append([]string{}, urls...)
	for index, target := range out {
		if !strings.EqualFold(strings.TrimSpace(target), instanceHomeURL) {
			continue
		}
		pageURL, err := a.ensureInstanceHomeURL(profile)
		if err != nil {
			logger.New("Browser").Warn("生成实例主页失败", logger.F("profile_id", profile.ProfileId), logger.F("error", err.Error()))
			out[index] = "about:blank"
			continue
		}
		out[index] = pageURL
	}
	return out
}
