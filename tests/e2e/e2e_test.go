//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/network"
	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	nethtml "golang.org/x/net/html"
)

const (
	baseURL = "http://127.0.0.1:64099"
	port    = "64099"
)

var tempDir string
var debugToken string
var expectedDebugHTTP500 atomic.Int32

func navigateBrowserPage(ctx context.Context, page string) error {
	debugErrorPage := page == "/debug/error500"
	if debugErrorPage {
		expectedDebugHTTP500.Add(1)
	}
	err := chromedp.Do(ctx, chromedp.Navigate(baseURL+page))
	if debugErrorPage {
		if err == nil {
			err = chromedp.Do(ctx, chromedp.Sleep(150*time.Millisecond))
		}
		expectedDebugHTTP500.Add(-1)
	}
	return err
}

func TestMain(m *testing.M) {
	tempDir = os.Getenv("PROJECT_E2E_TMP")
	if tempDir == "" {
		fmt.Fprintln(os.Stderr, "PROJECT_E2E_TMP must point to an isolated temporary directory")
		os.Exit(2)
	}

	for _, dir := range []string{"config", "data", "logs", "cache", "backup", "home"} {
		if err := os.MkdirAll(filepath.Join(tempDir, dir), 0o700); err != nil {
			fmt.Fprintf(os.Stderr, "create E2E directory: %v\n", err)
			os.Exit(2)
		}
	}
	configDir := filepath.Join(tempDir, "config", "server.d")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		fmt.Fprintf(os.Stderr, "create E2E config directory: %v\n", err)
		os.Exit(2)
	}
	configPath := filepath.Join(configDir, "security.yml")
	if err := os.WriteFile(configPath, []byte("server:\n  security:\n    allowlist:\n      - cidr: 127.0.0.1/32\n        description: E2E browser runner\n    blocklists:\n      enabled: false\n    geoip:\n      enabled: false\n"), 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "create E2E config: %v\n", err)
		os.Exit(2)
	}
	tokenBytes := make([]byte, 16)
	if _, err := rand.Read(tokenBytes); err != nil {
		fmt.Fprintf(os.Stderr, "generate E2E debug token: %v\n", err)
		os.Exit(2)
	}
	debugToken = "adm_" + hex.EncodeToString(tokenBytes)
	if err := os.WriteFile(filepath.Join(tempDir, "config", "secrets.yml"), []byte("server:\n  token: "+debugToken+"\n"), 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "create E2E secrets: %v\n", err)
		os.Exit(2)
	}

	logFile, err := os.OpenFile(filepath.Join(tempDir, "server.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		fmt.Fprintf(os.Stderr, "create server log: %v\n", err)
		os.Exit(2)
	}

	serverArgs := []string{"--debug", "--address", "127.0.0.1", "--port", port, "--config", filepath.Join(tempDir, "config"), "--data", filepath.Join(tempDir, "data"), "--log", filepath.Join(tempDir, "logs"), "--cache", filepath.Join(tempDir, "cache"), "--backup", filepath.Join(tempDir, "backup")}
	command := exec.Command("go", append([]string{"run", "./src"}, serverArgs...)...)
	if serverBinary := os.Getenv("PROJECT_E2E_SERVER_BINARY"); serverBinary != "" {
		command = exec.Command(serverBinary, serverArgs...)
	}
	command.Dir = "../.."
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Env = append(os.Environ(), "HOME="+filepath.Join(tempDir, "home"), "CONFIG_DIR="+filepath.Join(tempDir, "config"), "DATA_DIR="+filepath.Join(tempDir, "data"), "LOG_DIR="+filepath.Join(tempDir, "logs"), "CACHE_DIR="+filepath.Join(tempDir, "cache"), "BACKUP_DIR="+filepath.Join(tempDir, "backup"))
	command.Stdout = logFile
	command.Stderr = logFile
	if err := command.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "start E2E server: %v\n", err)
		os.Exit(2)
	}
	serverDone := make(chan error, 1)
	go func() { serverDone <- command.Wait() }()

	ready := false
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		response, err := http.Get(baseURL + "/server/healthz")
		if err == nil {
			response.Body.Close()
			if response.StatusCode == http.StatusOK {
				ready = true
				break
			}
		}
		select {
		case err := <-serverDone:
			logFile.Close()
			fmt.Fprintf(os.Stderr, "E2E server exited before becoming ready: %v\n", err)
			os.Exit(2)
		default:
		}
		time.Sleep(250 * time.Millisecond)
	}
	if !ready {
		syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		<-serverDone
		logFile.Close()
		fmt.Fprintf(os.Stderr, "E2E server did not become ready; inspect %s\n", filepath.Join(tempDir, "server.log"))
		os.Exit(2)
	}

	result := m.Run()
	if err := syscall.Kill(-command.Process.Pid, syscall.SIGTERM); err != nil && !strings.Contains(err.Error(), "no such process") {
		fmt.Fprintf(os.Stderr, "stop E2E server: %v\n", err)
	}
	select {
	case <-serverDone:
	case <-time.After(10 * time.Second):
		syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		<-serverDone
	}
	logFile.Close()
	os.Exit(result)
}

func TestThemedHTTPErrorPages(t *testing.T) {
	client := &http.Client{CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	missing, err := client.Get(baseURL + "/this-page-does-not-exist")
	if err != nil {
		t.Fatal(err)
	}
	missingBody, readErr := io.ReadAll(missing.Body)
	missing.Body.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	if missing.StatusCode != http.StatusNotFound || !strings.Contains(string(missingBody), "theme-dark") || !strings.Contains(string(missingBody), "404") {
		t.Errorf("404 page status=%d missing themed error content", missing.StatusCode)
	}

	request, err := http.NewRequest(http.MethodGet, baseURL+"/debug/error500", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+debugToken)
	internal, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	internalBody, readErr := io.ReadAll(internal.Body)
	internal.Body.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	if internal.StatusCode != http.StatusInternalServerError || !strings.Contains(string(internalBody), "theme-dark") || !strings.Contains(string(internalBody), "500") || strings.Contains(strings.ToLower(string(internalBody)), "goroutine") {
		t.Errorf("500 page status=%d missing themed error content or exposed a stack trace", internal.StatusCode)
	}
}

func TestSSRFeaturePages(t *testing.T) {
	pages := []struct {
		path    string
		content string
	}{
		{"/", "GitIgnore Template Server"},
		{"/search?q=python", "Search"},
		{"/template/Go", "Go"},
		{"/combine?templates=Go,Node", "Combine"},
		{"/categories", "Categories"},
		{"/list", "All Templates"},
		{"/stats", "Statistics"},
		{"/docs", "API Documentation"},
		{"/cli", "CLI"},
		{"/server", "About"},
		{"/server/about", "About"},
		{"/server/privacy", "Privacy"},
		{"/server/contact", "Contact"},
		{"/server/help", "Help"},
		{"/server/terms", "Terms"},
		{"/server/docs/swagger", "API Documentation"},
		{"/server/docs/graphql", "GraphQL"},
	}

	for _, page := range pages {
		t.Run(page.path, func(t *testing.T) {
			response, err := http.Get(baseURL + page.path)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			body, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatal(err)
			}
			if response.StatusCode != http.StatusOK {
				t.Fatalf("GET %s returned %d: %s", page.path, response.StatusCode, body)
			}
			if !strings.Contains(response.Header.Get("Content-Type"), "text/html") {
				t.Errorf("GET %s Content-Type = %q", page.path, response.Header.Get("Content-Type"))
			}
			for _, marker := range []string{"<title>", "<html", "charset", "name=\"viewport\"", page.content} {
				if !strings.Contains(string(body), marker) {
					t.Errorf("GET %s HTML missing %q", page.path, marker)
				}
			}
		})
	}

	response, err := http.Get(baseURL + "/template/not-a-real-template")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Errorf("unknown template returned %d; want 404", response.StatusCode)
	}
}

func TestFullCrawlInternalLinks(t *testing.T) {
	client := &http.Client{Timeout: 10 * time.Second}
	queue := []string{"/"}
	visited := make(map[string]bool)
	for len(queue) > 0 {
		path := queue[0]
		queue = queue[1:]
		if visited[path] {
			continue
		}
		visited[path] = true
		response, err := client.Get(baseURL + path)
		if err != nil {
			t.Errorf("GET %s failed: %v", path, err)
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(response.Body, 4<<20))
		response.Body.Close()
		if readErr != nil {
			t.Errorf("read %s: %v", path, readErr)
			continue
		}
		if response.StatusCode >= http.StatusBadRequest {
			t.Errorf("GET %s returned %d: %s", path, response.StatusCode, strings.TrimSpace(string(body)))
			continue
		}
		if !strings.Contains(strings.ToLower(response.Header.Get("Content-Type")), "text/html") {
			continue
		}
		parsed, err := url.Parse(baseURL)
		if err != nil {
			t.Fatal(err)
		}
		pageURL, err := parsed.Parse(path)
		if err != nil {
			t.Errorf("parse page URL %s: %v", path, err)
			continue
		}
		document, err := nethtml.Parse(bytes.NewReader(body))
		if err != nil {
			t.Errorf("parse HTML at %s: %v", path, err)
			continue
		}
		var links []string
		var collectLinks func(*nethtml.Node)
		collectLinks = func(node *nethtml.Node) {
			if node.Type == nethtml.ElementNode && node.Data == "a" {
				for _, attribute := range node.Attr {
					if attribute.Key == "href" {
						links = append(links, attribute.Val)
					}
				}
			}
			for child := node.FirstChild; child != nil; child = child.NextSibling {
				collectLinks(child)
			}
		}
		collectLinks(document)
		for _, href := range links {
			link, err := url.Parse(href)
			if err != nil || link.Scheme != "" && link.Scheme != "http" && link.Scheme != "https" || link.Host != "" && link.Host != parsed.Host {
				continue
			}
			resolved := pageURL.ResolveReference(link)
			if resolved.Host != parsed.Host || resolved.Path == "" || resolved.Path == "/static/" || strings.HasPrefix(resolved.Path, "/static/") {
				continue
			}
			resolved.Fragment = ""
			next := resolved.EscapedPath()
			if resolved.RawQuery != "" {
				next += "?" + resolved.RawQuery
			}
			if !visited[next] {
				queue = append(queue, next)
			}
		}
		if len(visited)+len(queue) > 20000 {
			t.Fatal("internal link crawl exceeded 20000 unique URLs")
		}
	}
	if len(visited) < 10 {
		t.Errorf("internal link crawl reached only %d URLs", len(visited))
	}
}

func TestOwnerTokenAndMCPFlows(t *testing.T) {
	request := func(method, path, token, body string, headers map[string]string) (*http.Response, []byte) {
		t.Helper()
		req, err := http.NewRequest(method, baseURL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		for key, value := range headers {
			req.Header.Set(key, value)
		}
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		return response, data
	}
	decodeData := func(body []byte) map[string]interface{} {
		t.Helper()
		var envelope struct {
			Data map[string]interface{} `json:"data"`
		}
		if err := json.Unmarshal(body, &envelope); err != nil {
			t.Fatalf("decode API response: %v: %s", err, body)
		}
		return envelope.Data
	}
	apiHeaders := map[string]string{"Content-Type": "application/json"}
	issued, body := request(http.MethodPost, "/api/v1/server/preferences/tokens/primary", "", "{}", apiHeaders)
	if issued.StatusCode != http.StatusCreated {
		t.Fatalf("issue primary token: status=%d body=%s", issued.StatusCode, body)
	}
	primary := decodeData(body)["owner_token"].(string)
	if duplicate, duplicateBody := request(http.MethodPost, "/api/v1/server/preferences/tokens/primary", primary, "{}", apiHeaders); duplicate.StatusCode != http.StatusConflict {
		t.Fatalf("issue duplicate primary: status=%d body=%s", duplicate.StatusCode, duplicateBody)
	}
	linkedResponse, linkedBody := request(http.MethodPost, "/api/v1/server/preferences/tokens", primary, `{"name":"e2e-client","scope":"read","expires":"never"}`, apiHeaders)
	if linkedResponse.StatusCode != http.StatusCreated {
		t.Fatalf("create linked token: status=%d body=%s", linkedResponse.StatusCode, linkedBody)
	}
	linkedData := decodeData(linkedBody)
	linked := linkedData["linked_token"].(string)
	linkedID := fmt.Sprint(linkedData["id"])
	if linkedID == "<nil>" || linkedID == "" {
		t.Fatalf("linked token response has no id: %s", linkedBody)
	}
	if denied, _ := request(http.MethodGet, "/api/v1/server/preferences/tokens", "", "", nil); denied.StatusCode != http.StatusUnauthorized {
		t.Errorf("owner-token list without a token returned %d; want 401", denied.StatusCode)
	}
	if denied, deniedBody := request(http.MethodGet, "/api/v1/server/preferences/tokens", linked, "", nil); denied.StatusCode != http.StatusForbidden {
		t.Errorf("linked token management returned %d; want 403: %s", denied.StatusCode, deniedBody)
	}
	callMCP := func(token string) (*http.Response, []byte) {
		return request(http.MethodPost, "/mcp", token, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_api_v1_templates_name","arguments":{"name":"Go"}},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}`, map[string]string{
			"Content-Type": "application/json", "Accept": "application/json, text/event-stream", "MCP-Protocol-Version": "2026-07-28",
			"Mcp-Method": "tools/call", "Mcp-Name": "get_api_v1_templates_name",
		})
	}
	if denied, _ := callMCP(""); denied.StatusCode != http.StatusUnauthorized {
		t.Errorf("MCP without token returned %d; want 401", denied.StatusCode)
	}
	for label, token := range map[string]string{"primary": primary, "linked": linked} {
		response, result := callMCP(token)
		if response.StatusCode != http.StatusOK || !bytes.Contains(result, []byte("Go")) || bytes.Contains(result, []byte(`"error"`)) {
			t.Errorf("MCP tools/call with %s token failed: status=%d body=%s", label, response.StatusCode, result)
		}
	}
	rotated, rotatedBody := request(http.MethodPost, "/api/v1/server/preferences/tokens/primary/rotate", primary, "{}", apiHeaders)
	if rotated.StatusCode != http.StatusOK {
		t.Fatalf("rotate primary: status=%d body=%s", rotated.StatusCode, rotatedBody)
	}
	newPrimary := decodeData(rotatedBody)["owner_token"].(string)
	if response, _ := callMCP(primary); response.StatusCode != http.StatusUnauthorized {
		t.Errorf("old primary remained valid after rotation: status=%d", response.StatusCode)
	}
	if response, body := callMCP(linked); response.StatusCode != http.StatusOK || !bytes.Contains(body, []byte("Go")) {
		t.Errorf("linked token did not survive primary rotation: status=%d body=%s", response.StatusCode, body)
	}
	linkRotate, linkRotateBody := request(http.MethodPost, "/api/v1/server/preferences/tokens/"+linkedID+"/rotate", newPrimary, "{}", apiHeaders)
	if linkRotate.StatusCode != http.StatusOK {
		t.Fatalf("rotate linked token: status=%d body=%s", linkRotate.StatusCode, linkRotateBody)
	}
	newLinked := decodeData(linkRotateBody)["linked_token"].(string)
	if response, _ := callMCP(linked); response.StatusCode != http.StatusUnauthorized {
		t.Errorf("old linked token remained valid after rotation: status=%d", response.StatusCode)
	}
	if response, body := callMCP(newLinked); response.StatusCode != http.StatusOK || !bytes.Contains(body, []byte("Go")) {
		t.Errorf("rotated linked token cannot call MCP: status=%d body=%s", response.StatusCode, body)
	}
	if revoked, revokedBody := request(http.MethodDelete, "/api/v1/server/preferences/tokens/"+linkedID, newPrimary, "", nil); revoked.StatusCode != http.StatusOK {
		t.Errorf("revoke linked token: status=%d body=%s", revoked.StatusCode, revokedBody)
	}
	if response, _ := callMCP(newLinked); response.StatusCode != http.StatusUnauthorized {
		t.Errorf("revoked linked token remained valid: status=%d", response.StatusCode)
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	webClient := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	page, err := webClient.Get(baseURL + "/server/preferences/tokens")
	if err != nil {
		t.Fatal(err)
	}
	pageHTML, err := io.ReadAll(page.Body)
	page.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	csrfMatch := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindSubmatch(pageHTML)
	if page.StatusCode != http.StatusOK || len(csrfMatch) != 2 {
		t.Fatalf("tokens page did not render a CSRF-protected new-token form: status=%d", page.StatusCode)
	}
	form := url.Values{"csrf_token": {string(csrfMatch[1])}}
	created, err := webClient.PostForm(baseURL+"/server/preferences/token/create", form)
	if err != nil {
		t.Fatal(err)
	}
	webHTML, err := io.ReadAll(created.Body)
	created.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	ownerCookieSet := false
	for _, cookie := range jar.Cookies(&url.URL{Scheme: "http", Host: "127.0.0.1:64099"}) {
		if strings.Contains(cookie.Name, "_owner_token_") && len(cookie.Value) == 36 && strings.HasPrefix(cookie.Value, "own_") {
			ownerCookieSet = true
		}
	}
	if created.StatusCode != http.StatusOK || !ownerCookieSet || !bytes.Contains(webHTML, []byte("primary-token-value")) {
		t.Errorf("web token creation did not set an owner cookie and render its one-time value: status=%d cookie=%v", created.StatusCode, ownerCookieSet)
	}
}

func TestSSRTemplateHasRealContent(t *testing.T) {
	response, err := http.Get(baseURL + "/api/v1/templates/Go")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || !strings.Contains(string(body), "Go") {
		t.Fatalf("Go template response status %d lacks template content", response.StatusCode)
	}
}

func TestGraphiQLRTLDoesNotOverflow(t *testing.T) {
	ctx := newBrowser(t, false)
	if err := chromedp.Do(ctx,
		chromedp.EmulateViewport(320, 640),
		chromedp.Func(func(ctx context.Context, target *chromedp.Target) error {
			_, err := cdp.Call(ctx, target, network.SetCookie, network.SetCookieParams{Name: "lang", Value: "ar", URL: baseURL})
			return err
		}),
		chromedp.Navigate(baseURL+"/server/docs/graphql"),
		chromedp.WaitVisible("#graphiql .graphiql-container"),
		chromedp.Sleep(time.Second),
	); err != nil {
		t.Fatal(err)
	}
	diagnostic, err := chromedp.Run(ctx, chromedp.Evaluate[string](`(() => {
		const offenders = Array.from(document.querySelectorAll("body *"))
			.map(element => ({element, rect: element.getBoundingClientRect()}))
			.filter(({element, rect}) => rect.width > innerWidth + 1 || rect.right > innerWidth + 1 || rect.left < -1 || element.scrollWidth > element.clientWidth + 100)
			.sort((a, b) => Math.max(b.rect.width, b.element.scrollWidth) - Math.max(a.rect.width, a.element.scrollWidth))
			.slice(0, 12)
			.map(({element, rect}) => element.tagName.toLowerCase() + "." + String(element.className).replace(/\s+/g, ".") + " rect=" + Math.round(rect.left) + ":" + Math.round(rect.right) + " size=" + element.clientWidth + "/" + element.scrollWidth + " pos=" + getComputedStyle(element).position + " left=" + getComputedStyle(element).left + " dir=" + getComputedStyle(element).direction + " parent=" + element.parentElement.className + " display=" + getComputedStyle(element).display + " visibility=" + getComputedStyle(element).visibility);
		return "root=" + document.documentElement.clientWidth + "/" + document.documentElement.scrollWidth + " body=" + document.body.clientWidth + "/" + document.body.scrollWidth + "\n" + offenders.join("\n");
	})()`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(diagnostic, "root=") && strings.Contains(diagnostic, " body=") {
		var rootWidth, viewportWidth int
		if _, err := fmt.Sscanf(diagnostic, "root=%d/%d", &viewportWidth, &rootWidth); err == nil && rootWidth > viewportWidth {
			t.Errorf("GraphiQL RTL page overflows: %s", diagnostic)
		}
	}
}

func TestDebugComponentsControlsMeetMobileMinimum(t *testing.T) {
	ctx := newBrowser(t, false)
	if err := chromedp.Do(ctx, chromedp.EmulateViewport(375, 812)); err != nil {
		t.Fatal(err)
	}
	if err := setExtraHTTPHeaders(ctx, network.Headers{"Authorization": "Bearer " + debugToken}); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(ctx,
		chromedp.Navigate(baseURL+"/debug/components"),
		chromedp.WaitVisible("main h1"),
	); err != nil {
		t.Fatal(err)
	}
	diagnostic, err := chromedp.Run(ctx, chromedp.Evaluate[string](`JSON.stringify(Array.from(document.querySelectorAll("input:not([type=hidden])")).map(input => {
		const style = getComputedStyle(input);
		const label = input.labels && input.labels.length ? input.labels[0] : null;
		const target = input.matches("input[type=checkbox], input[type=radio]") && label ? label : input;
		const rect = target.getBoundingClientRect();
		return {className: input.className, type: input.type, labelClass: label ? label.className : "", height: Math.round(rect.height), minBlockSize: style.minBlockSize, controlHeight: style.getPropertyValue("--control-height"), tapTarget: style.getPropertyValue("--tap-target"), visible: style.display !== "none" && style.visibility !== "hidden" && input.getClientRects().length > 0};
	}))`))
	if err != nil {
		t.Fatal(err)
	}
	var inputs []struct {
		ClassName     string `json:"className"`
		Type          string `json:"type"`
		LabelClass    string `json:"labelClass"`
		Height        int    `json:"height"`
		MinBlockSize  string `json:"minBlockSize"`
		ControlHeight string `json:"controlHeight"`
		TapTarget     string `json:"tapTarget"`
		Visible       bool   `json:"visible"`
	}
	if err := json.Unmarshal([]byte(diagnostic), &inputs); err != nil {
		t.Fatal(err)
	}
	for _, input := range inputs {
		if input.Visible && input.Height < 44 {
			t.Errorf("debug component control misses the mobile touch target: %+v", input)
		}
	}
}

func TestHeaderNavigationFitsTabletViewport(t *testing.T) {
	ctx := newBrowser(t, false)
	for _, language := range []string{"en", "ar"} {
		if err := chromedp.Do(ctx,
			chromedp.EmulateViewport(768, 1024),
			chromedp.Func(func(ctx context.Context, target *chromedp.Target) error {
				_, err := cdp.Call(ctx, target, network.SetCookie, network.SetCookieParams{Name: "lang", Value: language, URL: baseURL})
				return err
			}),
			chromedp.Navigate(baseURL+"/"),
			chromedp.WaitVisible(".site-header"),
			chromedp.Sleep(500*time.Millisecond),
		); err != nil {
			t.Fatalf("load tablet header in %s: %v", language, err)
		}
		diagnostic, err := chromedp.Run(ctx, chromedp.Evaluate[string](`JSON.stringify((() => {
			const rect = selector => {
				const element = document.querySelector(selector);
				const box = element.getBoundingClientRect();
				return {left: Math.round(box.left), right: Math.round(box.right), clientWidth: element.clientWidth, scrollWidth: element.scrollWidth};
			};
			return {width: innerWidth, scrollWidth: document.documentElement.scrollWidth, collapsed: document.documentElement.classList.contains("nav-collapsed"), header: rect(".site-header"), brand: rect(".site-brand"), links: rect(".nav-links"), actions: rect(".site-header-actions")};
		})())`))
		if err != nil {
			t.Fatal(err)
		}
		var layout struct {
			Width       int  `json:"width"`
			ScrollWidth int  `json:"scrollWidth"`
			Collapsed   bool `json:"collapsed"`
		}
		if err := json.Unmarshal([]byte(diagnostic), &layout); err != nil {
			t.Fatal(err)
		}
		if layout.ScrollWidth > layout.Width {
			t.Errorf("tablet header overflows in %s: %s", language, diagnostic)
		}
	}
}

func TestSwaggerUILayoutControls(t *testing.T) {
	ctx := newBrowser(t, false)
	if err := chromedp.Do(ctx,
		chromedp.EmulateViewport(320, 640),
		chromedp.Navigate(baseURL+"/server/docs/swagger"),
		chromedp.WaitVisible("#swagger-ui .info"),
	); err != nil {
		t.Fatal(err)
	}
	diagnostic, err := chromedp.Run(ctx, chromedp.Evaluate[string](`(() => {
		const headings = document.querySelectorAll("main h1");
		const smallTargets = Array.from(document.querySelectorAll("#swagger-ui a[href], #swagger-ui button, #swagger-ui [role=button]"))
			.filter(target => {
				const box = target.getBoundingClientRect();
				return getComputedStyle(target).display !== "none" && (box.width < 44 || box.height < 44);
			})
			.slice(0, 10)
			.map(target => target.tagName.toLowerCase() + " " + target.textContent.trim().slice(0, 24) + " " + Math.round(target.getBoundingClientRect().width) + "x" + Math.round(target.getBoundingClientRect().height));
		return "h1=" + headings.length + " small_targets=" + smallTargets.join(", ");
	})()`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(diagnostic, "h1=1 ") || strings.TrimPrefix(diagnostic, "h1=1 small_targets=") != "" {
		t.Errorf("Swagger UI layout is not accessible at 320px: %s", diagnostic)
	}
}

func TestGraphQLQueryAndSchema(t *testing.T) {
	request, err := http.NewRequest(http.MethodPost, baseURL+"/api/graphql", strings.NewReader(`{"query":"{ template(name: \"Go\") { name category } }"}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	var queryResult struct {
		Data struct {
			Template struct {
				Name     string `json:"name"`
				Category string `json:"category"`
			} `json:"template"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &queryResult); err != nil {
		t.Fatalf("decode GraphQL query response: %v: %s", err, body)
	}
	if response.StatusCode != http.StatusOK || queryResult.Data.Template.Name != "Go" || queryResult.Data.Template.Category == "" {
		t.Fatalf("GraphQL query status %d did not return the Go template: %s", response.StatusCode, body)
	}

	response, err = http.Post(baseURL+"/api/graphql", "application/json", strings.NewReader(`{"query":"{ __schema { types { name fields { name } } } }"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	schema, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	var schemaResult struct {
		Data struct {
			Schema struct {
				Types []struct {
					Name   string `json:"name"`
					Fields []struct {
						Name string `json:"name"`
					} `json:"fields"`
				} `json:"types"`
			} `json:"__schema"`
		} `json:"data"`
	}
	if err := json.Unmarshal(schema, &schemaResult); err != nil {
		t.Fatalf("decode GraphQL schema response: %v: %s", err, schema)
	}
	statsTypeHasTotalSize := false
	for _, typ := range schemaResult.Data.Schema.Types {
		if typ.Name != "Stats" {
			continue
		}
		for _, field := range typ.Fields {
			if field.Name == "totalSizeBytes" {
				statsTypeHasTotalSize = true
			}
		}
	}
	if response.StatusCode != http.StatusOK || !statsTypeHasTotalSize {
		t.Fatalf("GraphQL introspection status %d is incomplete: %s", response.StatusCode, schema)
	}
}

func TestSSRStaticAssetsLoad(t *testing.T) {
	response, err := http.Get(baseURL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	attribute := regexp.MustCompile(`(?:href|src)="(/[^"#]+)"`)
	for _, match := range attribute.FindAllSubmatch(body, -1) {
		path := string(match[1])
		asset, err := http.Get(baseURL + path)
		if err != nil {
			t.Errorf("fetch referenced asset %s: %v", path, err)
			continue
		}
		asset.Body.Close()
		if asset.StatusCode != http.StatusOK {
			t.Errorf("referenced asset %s returned %d", path, asset.StatusCode)
		}
	}
}

func newBrowser(t *testing.T, noJavaScript bool) context.Context {
	return newBrowserWithTimeout(t, noJavaScript, 30*time.Second)
}

func setExtraHTTPHeaders(ctx context.Context, headers network.Headers) error {
	return chromedp.Do(ctx, chromedp.Func(func(ctx context.Context, target *chromedp.Target) error {
		_, err := cdp.Call(ctx, target, network.SetExtraHTTPHeaders, network.SetExtraHTTPHeadersParams{Headers: headers})
		return err
	}))
}

func newBrowserWithTimeout(t *testing.T, noJavaScript bool, timeout time.Duration) context.Context {
	t.Helper()
	chromiumPath := "/usr/bin/chromium-browser"
	if _, err := os.Stat(chromiumPath); err != nil {
		chromiumPath = "/usr/bin/chromium"
	}
	options := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	options = append(options, chromedp.ExecPath(chromiumPath), chromedp.Flag("no-sandbox", true))
	allocator, cancelAllocator := chromedp.NewExecAllocator(context.Background(), options...)
	browser, cancelBrowser := chromedp.NewContext(allocator)
	ctx, cancelTimeout := context.WithTimeout(browser, timeout)
	var errorMu sync.Mutex
	var eventCollectors sync.WaitGroup
	var browserErrors []string
	eventContext, cancelEvents := context.WithCancel(ctx)
	t.Cleanup(func() {
		cancelEvents()
		eventCollectors.Wait()
		errorMu.Lock()
		if len(browserErrors) > 0 {
			t.Errorf("browser reported errors: %s", strings.Join(browserErrors, ", "))
		}
		errorMu.Unlock()
		if t.Failed() {
			artifacts := filepath.Join(tempDir, "artifacts")
			if err := os.MkdirAll(artifacts, 0o700); err == nil {
				name := strings.NewReplacer("/", "_", "\\", "_").Replace(t.Name())
				if html, err := chromedp.Run(ctx, chromedp.OuterHTML("html")); err == nil {
					os.WriteFile(filepath.Join(artifacts, name+".html"), []byte(html), 0o600)
				}
				if screenshot, err := chromedp.Run(ctx, chromedp.FullScreenshot(90)); err == nil {
					os.WriteFile(filepath.Join(artifacts, name+".png"), screenshot, 0o600)
				}
			}
		}
		cancelTimeout()
		cancelBrowser()
		cancelAllocator()
	})
	if err := chromedp.Do(ctx, chromedp.Func(func(ctx context.Context, target *chromedp.Target) error {
		if _, err := cdp.Call(ctx, target, cdpruntime.Enable, cdp.Empty{}); err != nil {
			return err
		}
		_, err := cdp.Call(ctx, target, network.Enable, network.EnableParams{})
		return err
	})); err != nil {
		t.Fatal(err)
	}
	eventCollectors.Add(2)
	go func() {
		defer eventCollectors.Done()
		for message, err := range chromedp.Console(eventContext) {
			if err != nil {
				return
			}
			if message.Type == chromedp.ConsoleError || message.IsException() {
				text := message.String()
				if strings.Contains(text, "Failed to load resource: the server responded with a status of 404") || strings.Contains(text, "Loading the font 'data:font/") || strings.Contains(text, "status of 500 (Internal Server Error)") && expectedDebugHTTP500.Load() > 0 {
					continue
				}
				errorMu.Lock()
				browserErrors = append(browserErrors, "browser console: "+text)
				errorMu.Unlock()
			}
		}
	}()
	go func() {
		defer eventCollectors.Done()
		for event, err := range chromedp.Events(eventContext, network.LoadingFailed) {
			if err != nil {
				return
			}
			errorMu.Lock()
			if event.ErrorText != "" && event.ErrorText != "net::ERR_BLOCKED_BY_CLIENT" {
				browserErrors = append(browserErrors, "failed browser request: "+event.ErrorText)
			}
			errorMu.Unlock()
		}
	}()
	if noJavaScript {
		if err := chromedp.Do(ctx, chromedp.Func(func(ctx context.Context, target *chromedp.Target) error {
			_, err := cdp.Call(ctx, target, emulation.SetScriptExecutionDisabled, emulation.SetScriptExecutionDisabledParams{Value: true})
			return err
		})); err != nil {
			t.Fatal(err)
		}
	}
	return ctx
}

func TestNoJSBrowserProgressiveEnhancement(t *testing.T) {
	ctx := newBrowser(t, true)
	if err := chromedp.Do(ctx, chromedp.Navigate(baseURL+"/")); err != nil {
		t.Fatal(err)
	}
	title, err := chromedp.Run(ctx, chromedp.Title())
	if err != nil {
		t.Fatal(err)
	}
	text, err := chromedp.Run(ctx, chromedp.Text("body"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(title, "gitignore") || !strings.Contains(strings.ToLower(text), "templates") {
		t.Fatalf("home page without JavaScript did not render its content: title=%q body=%q", title, text)
	}

	err = chromedp.Do(ctx,
		chromedp.Navigate(baseURL+"/search"),
		chromedp.SendKeys(`input[name="q"]`, "python"),
		chromedp.Submit(`input[name="q"]`),
		chromedp.WaitVisible("ul.grid li"),
	)
	if err != nil {
		t.Fatal(err)
	}
	title, err = chromedp.Run(ctx, chromedp.Location())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(title, "/search?q=python") {
		t.Errorf("search form did not submit without JavaScript: current URL %q", title)
	}

	if err := chromedp.Do(ctx,
		chromedp.Navigate(baseURL+"/combine"),
		chromedp.SendKeys(`input[name="templates"]`, "Go,Node"),
		chromedp.Submit(`input[name="templates"]`),
		chromedp.WaitVisible("main pre"),
	); err != nil {
		t.Fatal(err)
	}
	text, err = chromedp.Run(ctx, chromedp.Text("pre"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "Go") || !strings.Contains(text, "Node") {
		t.Errorf("template composition form failed without JavaScript: %s", text)
	}

	if err := chromedp.Do(ctx,
		chromedp.Navigate(baseURL+"/"),
		chromedp.Click(".theme-button"),
		chromedp.Sleep(250*time.Millisecond),
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible("html.theme-light"),
	); err != nil {
		t.Fatal(err)
	}
	title, err = chromedp.Run(ctx, chromedp.Evaluate[string](`document.documentElement.className`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(title, "theme-light") {
		t.Errorf("theme form did not select light mode without JavaScript: %q", title)
	}

	if err := chromedp.Do(ctx,
		chromedp.EmulateViewport(320, 640),
		chromedp.Navigate(baseURL+"/"),
		chromedp.Click(".nav-toggle"),
	); err != nil {
		t.Fatalf("open mobile navigation without JavaScript: %v", err)
	}
	checked, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`document.querySelector(".nav-checkbox").checked`))
	if err != nil {
		t.Fatal(err)
	}
	if !checked {
		t.Fatal("mobile navigation toggle did not open the drawer without JavaScript")
	}
	if err := chromedp.Do(ctx,
		chromedp.MouseClickXY(10, 320),
	); err != nil {
		t.Fatalf("close mobile navigation with scrim without JavaScript: %v", err)
	}
	checked, err = chromedp.Run(ctx, chromedp.Evaluate[bool](`document.querySelector(".nav-checkbox").checked`))
	if err != nil {
		t.Fatal(err)
	}
	if checked {
		t.Fatal("scrim did not close the drawer without JavaScript")
	}
	if err := chromedp.Do(ctx,
		chromedp.Click(".nav-toggle"),
		chromedp.Sleep(350*time.Millisecond),
		chromedp.Click(".nav-panel .nav-toggle"),
	); err != nil {
		t.Fatalf("close mobile navigation with close control without JavaScript: %v", err)
	}
	checked, err = chromedp.Run(ctx, chromedp.Evaluate[bool](`document.querySelector(".nav-checkbox").checked`))
	if err != nil {
		t.Fatal(err)
	}
	if checked {
		t.Fatal("close control did not close the drawer without JavaScript")
	}
}

func TestFullBrowserTemplateSearchAndComposition(t *testing.T) {
	ctx := newBrowser(t, false)
	if err := chromedp.Do(ctx, chromedp.Navigate(baseURL+"/search?q=python")); err != nil {
		t.Fatal(err)
	}
	text, err := chromedp.Run(ctx, chromedp.Text("body"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.ToLower(text), "python") {
		t.Errorf("search page did not render Python results: %s", text)
	}

	if err := chromedp.Do(ctx, chromedp.Navigate(baseURL+"/combine?templates=Go,Node")); err != nil {
		t.Fatal(err)
	}
	text, err = chromedp.Run(ctx, chromedp.Text("body"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "Go") || !strings.Contains(text, "Node") {
		t.Errorf("composer did not render both selected templates: %s", text)
	}
}

func TestFullBrowserThemesAndMobileLayout(t *testing.T) {
	ctx := newBrowser(t, false)
	if err := chromedp.Do(ctx, chromedp.Navigate(baseURL+"/")); err != nil {
		t.Fatal(err)
	}
	theme, err := chromedp.Run(ctx, chromedp.Evaluate[string](`document.documentElement.className`))
	if err != nil {
		t.Fatal(err)
	}
	darkColor, err := chromedp.Run(ctx, chromedp.Evaluate[string](`getComputedStyle(document.documentElement).getPropertyValue("--color-bg")`))
	if err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(ctx, chromedp.Click(".theme-button")); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(ctx, chromedp.Sleep(250*time.Millisecond), chromedp.Navigate(baseURL+"/")); err != nil {
		t.Fatal(err)
	}
	theme, err = chromedp.Run(ctx, chromedp.Evaluate[string](`document.documentElement.className`))
	if err != nil {
		t.Fatal(err)
	}
	lightColor, err := chromedp.Run(ctx, chromedp.Evaluate[string](`getComputedStyle(document.documentElement).getPropertyValue("--color-bg")`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(theme, "theme-light") || darkColor == lightColor {
		t.Errorf("JavaScript theme toggle did not change theme styles: theme=%q dark=%q light=%q", theme, darkColor, lightColor)
	}

	if err := chromedp.Do(ctx, chromedp.EmulateViewport(375, 812), chromedp.Click(".nav-toggle"), chromedp.Sleep(350*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	overflow, err := chromedp.Run(ctx, chromedp.Evaluate[string](`(() => {
		const root = document.documentElement;
		const offenders = Array.from(document.body.querySelectorAll("*"))
			.map(element => ({element, rect: element.getBoundingClientRect()}))
			.filter(({rect}) => rect.right > innerWidth + 1 || rect.left < -1)
			.slice(0, 5)
			.map(({element, rect}) => element.tagName.toLowerCase() + "." + String(element.className).replace(/\\s+/g, ".") + ":" + Math.round(rect.left) + "-" + Math.round(rect.right));
		const scrollers = Array.from(document.body.querySelectorAll("*"))
			.filter(element => element.scrollWidth > element.clientWidth + 1)
			.slice(0, 5)
			.map(element => element.tagName.toLowerCase() + "." + String(element.className).replace(/\\s+/g, ".") + ":" + element.clientWidth + "/" + element.scrollWidth + "/" + getComputedStyle(element).overflowX);
		return root.scrollWidth > innerWidth ? root.scrollWidth + "/" + innerWidth + " " + offenders.join(",") + " scrollers=" + scrollers.join(",") : "";
	})()`))
	if err != nil {
		t.Fatal(err)
	}
	navigationVisible, err := chromedp.Run(ctx, chromedp.Evaluate[string](`(() => {
		const checkbox = document.querySelector(".nav-checkbox");
		const panel = document.querySelector(".nav-panel");
		return JSON.stringify({checked: checkbox.checked, visible: Array.from(panel.querySelectorAll("a")).every(link => getComputedStyle(link).visibility === "visible" && link.getClientRects().length > 0), selectorMatches: panel.matches(".nav-checkbox:checked ~ .nav-panel"), transform: getComputedStyle(panel).transform, checkboxParent: checkbox.parentElement.tagName, panelParent: panel.parentElement.tagName});
	})()`))
	if err != nil {
		t.Fatal(err)
	}
	if overflow != "" || !strings.Contains(navigationVisible, `"visible":true`) {
		t.Errorf("mobile layout is unusable: horizontal overflow=%q navigation=%s", overflow, navigationVisible)
	}
}

func registeredBrowserPages() []string {
	return []string{
		"/", "/search", "/search?q=python", "/template/Go", "/combine?templates=Go,Node",
		"/categories", "/list", "/stats", "/docs", "/cli", "/server", "/server/about",
		"/server/privacy", "/server/contact", "/server/contact?type=abuse", "/server/contact?type=abuse&sent=1", "/server/help",
		"/server/help/mcp", "/server/preferences", "/server/preferences/sync", "/server/preferences/tokens",
		"/server/terms", "/server/dpo", "/server/security", "/server/security/policy", "/server/security/thanks",
		"/server/security/report/invalid", "/server/docs/swagger", "/server/docs/graphql", "/debug/components",
		"/debug/error500", "/this-page-does-not-exist",
	}
}

func TestAccessibilityContrastAllPages(t *testing.T) {
	axeSource, err := os.ReadFile(filepath.Join("vendor", "axe.min.js"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := newBrowserWithTimeout(t, false, 10*time.Minute)
	if err := chromedp.Do(ctx, chromedp.EmulateViewport(1280, 800)); err != nil {
		t.Fatal(err)
	}
	reportedContrast := map[string]bool{}
	for _, theme := range []string{"dark", "light"} {
		if err := chromedp.Do(ctx, chromedp.Func(func(ctx context.Context, target *chromedp.Target) error {
			_, err := cdp.Call(ctx, target, network.SetCookie, network.SetCookieParams{Name: "theme", Value: theme, URL: baseURL})
			return err
		})); err != nil {
			t.Fatalf("set %s theme: %v", theme, err)
		}
		for _, page := range registeredBrowserPages() {
			headers := network.Headers{}
			if page == "/debug/components" || page == "/debug/error500" {
				headers["Authorization"] = "Bearer " + debugToken
			}
			if err := setExtraHTTPHeaders(ctx, headers); err != nil {
				t.Fatalf("set headers for %s: %v", page, err)
			}
			if err := navigateBrowserPage(ctx, page); err != nil {
				t.Fatalf("navigate to %s in %s theme: %v", page, theme, err)
			}
			injectAxe := "(function(){\n" + string(axeSource) + "\nreturn window.axe.version;})()"
			version, err := chromedp.Run(ctx, chromedp.Evaluate[string](injectAxe))
			if err != nil {
				t.Fatalf("inject axe-core on %s in %s theme: %v", page, theme, err)
			}
			if version != "4.14.0" {
				t.Fatalf("unexpected axe-core version on %s: %s", page, version)
			}
			resultJSON, err := chromedp.Run(ctx, chromedp.Evaluate[string](`axe.run(document, {runOnly: {type: "rule", values: ["color-contrast"]}}).then(JSON.stringify)`, chromedp.EvalAwaitPromise))
			if err != nil {
				t.Fatalf("run axe-core on %s in %s theme: %v", page, theme, err)
			}
			var result struct {
				Violations []struct {
					ID    string `json:"id"`
					Nodes []struct {
						Target  []string `json:"target"`
						Summary string   `json:"failureSummary"`
					} `json:"nodes"`
				} `json:"violations"`
			}
			if err := json.Unmarshal([]byte(resultJSON), &result); err != nil {
				t.Fatalf("decode axe-core result for %s: %v", page, err)
			}
			for _, violation := range result.Violations {
				for _, node := range violation.Nodes {
					target := strings.Join(node.Target, ", ")
					key := theme + ":" + target
					if reportedContrast[key] {
						continue
					}
					reportedContrast[key] = true
					t.Errorf("axe %s contrast on %s in %s theme at %s: %s", violation.ID, page, theme, target, strings.TrimSpace(node.Summary))
				}
			}
		}
	}
}

func TestLayoutReviewMatrixAllPages(t *testing.T) {
	const workerCount = 4
	contexts := make([]context.Context, workerCount)
	for worker := range contexts {
		contexts[worker] = newBrowserWithTimeout(t, false, 20*time.Minute)
	}
	viewports := []struct {
		width  int
		height int
	}{
		{320, 640}, {375, 812}, {390, 844}, {639, 800}, {640, 800}, {767, 900}, {768, 1024}, {820, 1180},
		{1023, 768}, {1024, 768}, {1279, 800}, {1280, 800}, {1440, 900}, {1920, 1080},
	}
	themes := []string{"dark", "light", "auto"}
	languages := []string{"en", "ar"}
	pages := registeredBrowserPages()
	layoutFailureCount := 0
	layoutFailureSamples := make([]string, 0, 20)
	var failureMu sync.Mutex
	var workerErrors []string
	layoutCheck := `(() => {
		const failures = [];
		const root = document.documentElement;
		if (root.scrollWidth > window.innerWidth) {
			const offenders = Array.from(document.body.querySelectorAll("*"))
				.map(element => ({element, rect: element.getBoundingClientRect()}))
				.filter(({rect}) => rect.width > window.innerWidth + 1 || rect.right > window.innerWidth + 1 || rect.left < -1)
				.sort((a, b) => b.rect.right - a.rect.right)
				.slice(0, 3)
				.map(({element, rect}) => element.tagName.toLowerCase() + "." + String(element.className).replace(/\s+/g, ".") + ":" + Math.round(rect.left) + "-" + Math.round(rect.right));
			failures.push("horizontal overflow " + root.scrollWidth + "/" + window.innerWidth + " " + offenders.join(","));
		}
		if (root.getAttribute("dir") !== __DIR__) failures.push("wrong text direction");
		if (new URLSearchParams(location.search).get("sent") === "1") {
			const flash = document.querySelector('.alert-success[role="status"]');
			if (!flash || !flash.textContent.trim()) failures.push("success flash is missing or empty");
		}
		const visible = element => {
			if (element.matches(".skip-link") && document.activeElement !== element) return false;
			if (element.closest('[aria-hidden="true"]')) return false;
			const style = getComputedStyle(element);
			return style.display !== "none" && style.visibility !== "hidden" && element.getClientRects().length > 0;
		};
		const clippedByAncestor = (element, box) => {
			for (let ancestor = element.parentElement; ancestor && ancestor !== document.body; ancestor = ancestor.parentElement) {
				const style = getComputedStyle(ancestor);
				if (!/(auto|scroll|hidden|clip)/.test(style.overflowX)) continue;
				const clip = ancestor.getBoundingClientRect();
				if (box.left < clip.left || box.right > clip.right) return true;
			}
			return false;
		};
		for (const element of document.body.querySelectorAll("*")) {
			if (!visible(element)) continue;
			const box = element.getBoundingClientRect();
			if ((box.left < -1 || box.right > window.innerWidth + 1) && !clippedByAncestor(element, box)) {
				failures.push("visible element exceeds viewport: " + element.tagName.toLowerCase() + "." + String(element.className).replace(/\s+/g, ".") + " " + Math.round(box.left) + "-" + Math.round(box.right));
			}
		}
		for (const select of document.querySelectorAll("select")) {
			if (select.options.length === 0) failures.push("select without options");
		}
		for (const control of document.querySelectorAll("input:not([type=hidden]), select, textarea")) {
			if (!control.labels || control.labels.length === 0) {
				if (!control.hasAttribute("aria-label") && !control.hasAttribute("aria-labelledby")) failures.push("unlabeled form control");
			}
		}
		const headings = document.querySelectorAll("main h1");
		if (headings.length !== 1) failures.push("page must have exactly one h1");
		const targets = document.querySelectorAll("a[href], button, input:not([type=hidden]), select, textarea:not(.CodeMirror textarea), summary, [role=button]");
		for (const target of targets) {
			const minimumTarget = window.innerWidth < 768 ? 44 : 24;
			if (!visible(target)) continue;
			if (target.matches("a[href]") && target.closest("p, td, th, .cookie-message")) continue;
			let box = target.getBoundingClientRect();
			if (target.matches("input[type=checkbox], input[type=radio]") && target.labels && target.labels.length) box = target.labels[0].getBoundingClientRect();
			if (box.width < minimumTarget || box.height < minimumTarget) failures.push("small touch target: " + target.tagName.toLowerCase() + " " + target.textContent.trim().slice(0, 24) + " " + Math.round(box.width) + "x" + Math.round(box.height) + " < " + minimumTarget);
		}
		return failures.slice(0, 20).join("; ");
	})()`
	type variant struct {
		viewport struct{ width, height int }
		theme    string
		language string
	}
	variants := make([]variant, 0, len(viewports)*len(themes)*len(languages))
	for _, viewport := range viewports {
		for _, theme := range themes {
			for _, language := range languages {
				variants = append(variants, variant{
					viewport: struct{ width, height int }{viewport.width, viewport.height},
					theme:    theme,
					language: language,
				})
			}
		}
	}
	workerVariants := make([][]variant, workerCount)
	for index, item := range variants {
		workerVariants[index%workerCount] = append(workerVariants[index%workerCount], item)
	}
	var workers sync.WaitGroup
	for worker, ctx := range contexts {
		workers.Add(1)
		go func(ctx context.Context, items []variant) {
			defer workers.Done()
			for _, item := range items {
				direction := "ltr"
				if item.language == "ar" {
					direction = "rtl"
				}
				if err := chromedp.Do(ctx,
					chromedp.EmulateViewport(int64(item.viewport.width), int64(item.viewport.height)),
					chromedp.Func(func(ctx context.Context, target *chromedp.Target) error {
						for _, cookie := range []network.SetCookieParams{
							{Name: "theme", Value: item.theme, URL: baseURL},
							{Name: "lang", Value: item.language, URL: baseURL},
						} {
							if _, err := cdp.Call(ctx, target, network.SetCookie, cookie); err != nil {
								return err
							}
						}
						return nil
					}),
				); err != nil {
					failureMu.Lock()
					workerErrors = append(workerErrors, fmt.Sprintf("set viewport/theme/language for %dx%d theme=%s lang=%s: %v", item.viewport.width, item.viewport.height, item.theme, item.language, err))
					failureMu.Unlock()
					continue
				}
				script := strings.ReplaceAll(layoutCheck, "__DIR__", `"`+direction+`"`)
				for _, page := range pages {
					headers := network.Headers{}
					if page == "/debug/components" || page == "/debug/error500" {
						headers["Authorization"] = "Bearer " + debugToken
					}
					if err := setExtraHTTPHeaders(ctx, headers); err != nil {
						failureMu.Lock()
						workerErrors = append(workerErrors, fmt.Sprintf("set headers for %s at %dx%d theme=%s lang=%s: %v", page, item.viewport.width, item.viewport.height, item.theme, item.language, err))
						failureMu.Unlock()
						break
					}
					if err := navigateBrowserPage(ctx, page); err != nil {
						failureMu.Lock()
						workerErrors = append(workerErrors, fmt.Sprintf("navigate %s at %dx%d theme=%s lang=%s: %v", page, item.viewport.width, item.viewport.height, item.theme, item.language, err))
						failureMu.Unlock()
						break
					}
					failures, err := chromedp.Run(ctx, chromedp.Evaluate[string](script))
					if err != nil {
						failureMu.Lock()
						workerErrors = append(workerErrors, fmt.Sprintf("inspect %s at %dx%d theme=%s lang=%s: %v", page, item.viewport.width, item.viewport.height, item.theme, item.language, err))
						failureMu.Unlock()
						break
					}
					if failures != "" {
						failureMu.Lock()
						layoutFailureCount++
						if len(layoutFailureSamples) < cap(layoutFailureSamples) {
							layoutFailureSamples = append(layoutFailureSamples, fmt.Sprintf("%s at %dx%d theme=%s lang=%s: %s", page, item.viewport.width, item.viewport.height, item.theme, item.language, failures))
						}
						failureMu.Unlock()
					}
				}
			}
		}(ctx, workerVariants[worker])
	}
	workers.Wait()
	if layoutFailureCount > 0 {
		t.Errorf("layout review matrix found %d failing page checks; first %d: %s", layoutFailureCount, len(layoutFailureSamples), strings.Join(layoutFailureSamples, " | "))
	}
	for _, err := range workerErrors {
		t.Error(err)
	}
	ctx := contexts[0]

	if err := chromedp.Do(ctx,
		chromedp.EmulateViewport(320, 640),
		chromedp.Func(func(ctx context.Context, target *chromedp.Target) error {
			_, err := cdp.Call(ctx, target, network.SetCookie, network.SetCookieParams{Name: "lang", Value: "ar", URL: baseURL})
			return err
		}),
		chromedp.Navigate(baseURL+"/"),
		chromedp.Click(".nav-toggle"),
		chromedp.Sleep(350*time.Millisecond),
	); err != nil {
		t.Fatalf("open Arabic mobile navigation: %v", err)
	}
	drawerFailures, err := chromedp.Run(ctx, chromedp.Evaluate[string](`(() => {
		const failures = [];
		const panel = document.querySelector(".nav-panel");
		const scrim = document.querySelector(".nav-overlay");
		const panelBox = panel.getBoundingClientRect();
		const scrimBox = scrim.getBoundingClientRect();
		const desktopLinks = Array.from(document.querySelectorAll(".nav-links a"), link => link.getAttribute("href"));
		const drawerLinks = Array.from(panel.querySelectorAll("a"), link => link.getAttribute("href"));
		if (panelBox.height < window.innerHeight - 1 || panelBox.top > 1 || panelBox.bottom < window.innerHeight - 1) failures.push("drawer does not cover the viewport height");
		if (scrimBox.width < window.innerWidth - 1 || scrimBox.height < window.innerHeight - 1 || scrimBox.left > 1 || scrimBox.top > 1) failures.push("scrim does not cover the viewport");
		if (JSON.stringify(desktopLinks) !== JSON.stringify(drawerLinks)) failures.push("drawer links differ from desktop navigation order");
		if (panel.querySelectorAll("a").length === 0 || Array.from(panel.querySelectorAll("a")).some(link => !link.getClientRects().length)) failures.push("drawer navigation links are not visible");
		if (getComputedStyle(document.body).overflow !== "hidden") failures.push("background page is still scrollable");
		if (getComputedStyle(panel).backgroundColor === "rgba(0, 0, 0, 0)") failures.push("drawer surface is transparent");
		if (Number(getComputedStyle(panel).zIndex) <= Number(getComputedStyle(scrim).zIndex)) failures.push("drawer is not above its scrim");
		if (!panel.contains(document.activeElement)) failures.push("opening the drawer did not move focus inside");
		return failures.join("; ");
	})()`))
	if err != nil {
		t.Fatalf("inspect open mobile drawer: %v", err)
	}
	if drawerFailures != "" {
		t.Errorf("open mobile drawer: %s", drawerFailures)
	}
	if _, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`document.dispatchEvent(new KeyboardEvent("keydown", {key:"Escape", bubbles:true}))`)); err != nil {
		t.Fatalf("close drawer with Escape: %v", err)
	}
	closedByEscape, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`!document.querySelector(".nav-checkbox").checked && document.activeElement === document.querySelector(".nav-toggle")`))
	if err != nil {
		t.Fatalf("check Escape close: %v", err)
	}
	if !closedByEscape {
		t.Error("Escape did not close the drawer and return focus to its toggle")
	}
	if err := chromedp.Do(ctx,
		chromedp.Click(".nav-toggle"),
		chromedp.Click(".nav-overlay"),
	); err != nil {
		t.Fatalf("close drawer with scrim: %v", err)
	}
	closedByEscape, err = chromedp.Run(ctx, chromedp.Evaluate[bool](`!document.querySelector(".nav-checkbox").checked`))
	if err != nil {
		t.Fatalf("check scrim close: %v", err)
	}
	if !closedByEscape {
		t.Error("scrim click did not close the drawer")
	}
}

func TestComponentGalleryDialogBehavior(t *testing.T) {
	ctx := newBrowserWithTimeout(t, false, time.Minute)
	if err := setExtraHTTPHeaders(ctx, network.Headers{"Authorization": "Bearer " + debugToken}); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(ctx, chromedp.Navigate(baseURL+"/debug/components"), chromedp.WaitReady("body")); err != nil {
		t.Fatal(err)
	}
	if _, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`(() => { document.querySelector("#cookie-consent")?.remove(); return true; })()`)); err != nil {
		t.Fatal(err)
	}
	appLoaded, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`typeof completeBootRender === "function"`))
	if err != nil || !appLoaded {
		t.Fatalf("application JavaScript did not initialize: loaded=%t err=%v", appLoaded, err)
	}
	err = chromedp.Do(ctx,
		chromedp.WaitVisible(`[data-js-dialog-open="gallery-modal-dialog"]`),
		chromedp.Click(`[data-js-dialog-open="gallery-modal-dialog"]`),
		chromedp.WaitVisible("#gallery-modal-dialog[open]"),
	)
	if err != nil {
		t.Fatal(err)
	}
	open, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`document.querySelector("#gallery-modal-dialog").open`))
	if err != nil || !open {
		t.Fatalf("gallery dialog did not open: open=%t err=%v", open, err)
	}
	focusTrapped, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`(() => { const dialog = document.querySelector("#gallery-modal-dialog"); document.querySelector(".site-brand")?.focus(); return dialog.contains(document.activeElement); })()`))
	if err != nil || !focusTrapped {
		t.Fatalf("gallery dialog did not contain focus: trapped=%t err=%v", focusTrapped, err)
	}
	if err := chromedp.Do(ctx, chromedp.KeyEvent(kb.Escape)); err != nil {
		t.Fatalf("press Escape for gallery dialog: %v", err)
	}
	closed, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`!document.querySelector("#gallery-modal-dialog").open`))
	if err != nil || !closed {
		t.Fatalf("gallery dialog did not close on Escape: closed=%t err=%v", closed, err)
	}
	err = chromedp.Do(ctx,
		chromedp.Click(`[data-js-dialog-open="gallery-modal-dialog"]`),
		chromedp.Click(`#gallery-modal-dialog [data-js-dialog-close]`),
	)
	if err != nil {
		t.Fatal(err)
	}
	closed, err = chromedp.Run(ctx, chromedp.Evaluate[bool](`!document.querySelector("#gallery-modal-dialog").open`))
	if err != nil || !closed {
		t.Fatalf("gallery dialog did not close from its cancel action: closed=%t err=%v", closed, err)
	}
	if err := chromedp.Do(ctx, chromedp.Click(`[data-js-dialog-open="gallery-modal-dialog"]`)); err != nil {
		t.Fatal(err)
	}
	_, err = chromedp.Run(ctx, chromedp.Evaluate[bool](`document.querySelector("#gallery-modal-dialog").dispatchEvent(new MouseEvent("click", {bubbles:true}))`))
	if err != nil {
		t.Fatal(err)
	}
	closed, err = chromedp.Run(ctx, chromedp.Evaluate[bool](`!document.querySelector("#gallery-modal-dialog").open`))
	if err != nil || !closed {
		t.Fatalf("gallery dialog did not close on backdrop: closed=%t err=%v", closed, err)
	}
}

func TestLayoutStressValuesAndUIStates(t *testing.T) {
	ctx := newBrowserWithTimeout(t, false, 60*time.Second)
	if err := chromedp.Do(ctx, chromedp.EmulateViewport(320, 640), chromedp.Navigate(baseURL+"/search?q=__e2e_empty_search_9f8c__")); err != nil {
		t.Fatal(err)
	}
	emptyCount, err := chromedp.Run(ctx, chromedp.Evaluate[int](`document.querySelectorAll("ul.grid li").length`))
	if err != nil {
		t.Fatal(err)
	}
	if emptyCount != 0 {
		t.Errorf("empty search rendered %d results", emptyCount)
	}
	if err := chromedp.Do(ctx, chromedp.Navigate(baseURL+"/template/not-a-real-template")); err != nil {
		t.Fatal(err)
	}
	errorState, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`document.querySelector("h1")?.textContent.trim() === "not-a-real-template" && document.querySelector("main")?.textContent.includes("Template not found.")`))
	if err != nil {
		t.Fatal(err)
	}
	if !errorState {
		t.Error("unknown template did not render the error state")
	}
	if err := chromedp.Do(ctx, chromedp.Navigate(baseURL+"/server/preferences")); err != nil {
		t.Fatal(err)
	}
	disabledState, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`Boolean(document.querySelector("input:disabled"))`))
	if err != nil {
		t.Fatal(err)
	}
	if !disabledState {
		t.Error("preferences page did not expose its disabled essential-cookie control")
	}
	if err := chromedp.Do(ctx, chromedp.Navigate(baseURL+"/list")); err != nil {
		t.Fatal(err)
	}
	stressState, err := chromedp.Run(ctx, chromedp.Evaluate[string](`(() => {
			const list = document.querySelector("ul.grid");
			if (!list) return "missing list";
			const onion = "a".repeat(56) + ".onion";
			const token = "t".repeat(64);
			const name = "n".repeat(64);
			const longTranslation = "واجهة المستخدم متعددة اللغات ".repeat(12);
			for (const count of [0, 1, 25]) {
				list.replaceChildren();
				for (let i = 0; i < count; i++) {
					const item = document.createElement("li");
					const link = document.createElement("a");
					link.href = "#stress-" + i;
					link.textContent = [onion, token, name, longTranslation, String(i)].join(" ");
					item.appendChild(link);
					list.appendChild(item);
				}
				if (list.children.length !== count) return "wrong list count: " + count;
				document.documentElement.style.fontSize = "200%";
				if (document.documentElement.scrollWidth > window.innerWidth) {
					const overflow = Array.from(document.querySelectorAll("body *"))
						.map(element => ({element, box: element.getBoundingClientRect()}))
						.filter(item => !item.element.closest(".nav-panel") && (item.box.right > window.innerWidth + 1 || item.element.scrollWidth > item.element.clientWidth + 1))
						.sort((left, right) => right.element.scrollWidth - right.element.clientWidth - (left.element.scrollWidth - left.element.clientWidth))
						.slice(0, 12)
						.map(element => {
							const node = element.element;
							const box = element.box;
							return node.tagName.toLowerCase() + (typeof node.className === "string" && node.className ? "." + node.className : "") + ":" + Math.round(box.left) + "-" + Math.round(box.right) + " width=" + Math.round(box.width) + " scroll=" + node.clientWidth + "/" + node.scrollWidth + " overflow=" + getComputedStyle(node).overflow;
						});
					return "horizontal overflow with " + count + " items at 200% zoom (" + document.documentElement.scrollWidth + "/" + window.innerWidth + ", html=" + document.documentElement.clientWidth + ", body=" + document.body.clientWidth + "): " + overflow.join(", ");
				}
			}
			return "";
		})()`))
	if err != nil {
		t.Fatal(err)
	}
	if stressState != "" {
		t.Errorf("stress content layout: %s", stressState)
	}
	loaded, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`document.readyState === "complete" && document.querySelectorAll('[aria-busy="true"]').length === 0`))
	if err != nil {
		t.Fatal(err)
	}
	if !loaded {
		t.Error("page remained in a loading state after navigation completed")
	}
}
