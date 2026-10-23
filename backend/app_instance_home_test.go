package backend

import (
	"ant-chrome/backend/internal/browser"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstanceHomeGeneratesPrivateProfilePage(t *testing.T) {
	app := NewApp(t.TempDir())
	profile := &browser.Profile{
		ProfileId:     "profile-home-1",
		ProfileName:   `<img src=x onerror="alert(1)"> Ethan`,
		LaunchCode:    "AB12CD",
		ProxyBindName: "DataImpulse #1",
		ProxyConfig:   "socks5://secret-user:secret-pass@example.net:1080",
		Tags:          []string{"工作", "测试"},
	}
	pageURL, err := app.ensureInstanceHomeURL(profile)
	if err != nil {
		t.Fatalf("ensureInstanceHomeURL: %v", err)
	}
	parsed, err := url.Parse(pageURL)
	if err != nil || parsed.Scheme != "file" {
		t.Fatalf("invalid file URL: %s, %v", pageURL, err)
	}
	page, err := os.ReadFile(filepath.FromSlash(parsed.Path))
	if err != nil {
		t.Fatalf("read page: %v", err)
	}
	content := string(page)
	for _, wanted := range []string{"AB12CD", "DataImpulse #1", "socks5://example.net:1080", "当前出口网络", "api.ipify.org", "ipwho.is"} {
		if !strings.Contains(content, wanted) {
			t.Errorf("page missing %q", wanted)
		}
	}
	for _, forbidden := range []string{`<img src=x onerror="alert(1)">`, "secret-user", "secret-pass"} {
		if strings.Contains(content, forbidden) {
			t.Errorf("page leaked unsafe data %q", forbidden)
		}
	}
	icon, err := os.ReadFile(filepath.Join(filepath.Dir(parsed.Path), "icon.svg"))
	if err != nil || !strings.Contains(string(icon), "AB") {
		t.Fatalf("missing profile favicon: %v", err)
	}
	resolved := app.resolveInstanceHomeStartURLs(profile, []string{"about:blank", instanceHomeURL})
	if len(resolved) != 2 || resolved[0] != "about:blank" || !strings.HasPrefix(resolved[1], "file:") {
		t.Fatalf("unexpected resolved URLs: %v", resolved)
	}
}

func TestDefaultStartURLsWithInstanceHome(t *testing.T) {
	urls := defaultStartURLsWithInstanceHome(browserStartInput{}, []string{"https://example.com"}, nil)
	if len(urls) != 2 || urls[0] != instanceHomeURL || urls[1] != "https://example.com" {
		t.Fatalf("normal start URLs = %v", urls)
	}
	urls = defaultStartURLsWithInstanceHome(browserStartInput{StartURLs: []string{"https://automation.example"}}, nil, nil)
	if len(urls) != 0 {
		t.Fatalf("explicit automation URL should not add home: %v", urls)
	}
	urls = defaultStartURLsWithInstanceHome(browserStartInput{SkipDefaultStartURLs: true}, nil, nil)
	if len(urls) != 0 {
		t.Fatalf("skipDefaultStartURLs should not add home: %v", urls)
	}
}
