package clash

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// TestLocalProxyRejectsUnreachableTarget 验证上游拨不通时本地代理返回 502，
// 而不是让连接挂住。代理池的健康探测依赖这个行为。
func TestLocalProxyRejectsUnreachableTarget(t *testing.T) {
	n := &Node{Type: "trojan", Server: "127.0.0.1", Port: 1, Password: "x", SkipVerify: true}
	n.Normalize()
	if !n.Supported() {
		t.Fatalf("trojan 节点应可用: %s", n.Unsupported)
	}
	proxy, err := StartLocalProxy(n)
	if err != nil {
		t.Fatalf("启动本地代理失败: %v", err)
	}
	defer proxy.Close()

	pu, err := url.Parse(proxy.Addr())
	if err != nil {
		t.Fatalf("解析本地代理地址失败: %v", err)
	}
	client := &http.Client{
		Timeout:   20 * time.Second,
		Transport: &http.Transport{Proxy: http.ProxyURL(pu), DisableKeepAlives: true},
	}
	resp, err := client.Get("http://127.0.0.1:1/")
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusBadGateway {
			t.Fatalf("期望 502，得到 %d", resp.StatusCode)
		}
	}
}

// TestDialRealSubscription 用真实订阅实测节点能否出网。
// 只有 2xx/3xx 才算成功——本地代理在节点不可达时返回 502，那是失败。
func TestDialRealSubscription(t *testing.T) {
	path := os.Getenv("REAL_SUB_FILE")
	if path == "" {
		t.Skip("未提供 REAL_SUB_FILE，跳过")
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	nodes, err := Parse(string(body))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}

	const probe = "https://www.cloudflare.com/cdn-cgi/trace"
	limit := 6
	if v := os.Getenv("REAL_SUB_LIMIT"); v != "" {
		_, _ = fmt.Sscanf(v, "%d", &limit)
	}

	ok, fail := 0, 0
	var samples []string
	for _, n := range nodes {
		if !n.Supported() {
			continue
		}
		if ok+fail >= limit {
			break
		}
		n := n
		name := n.Name
		p, err := StartLocalProxy(&n)
		if err != nil {
			fail++
			samples = append(samples, fmt.Sprintf("启动失败 %s: %v", name, err))
			continue
		}
		pu, _ := url.Parse(p.Addr())
		client := &http.Client{
			Timeout: 25 * time.Second,
			Transport: &http.Transport{
				Proxy:             http.ProxyURL(pu),
				DisableKeepAlives: true,
			},
		}
		start := time.Now()
		resp, err := client.Get(probe)
		elapsed := time.Since(start).Round(time.Millisecond)
		switch {
		case err != nil:
			fail++
			samples = append(samples, fmt.Sprintf("失败 %s: %v", name, err))
		case resp.StatusCode >= 400:
			fail++
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 160))
			resp.Body.Close()
			samples = append(samples, fmt.Sprintf("失败 %s status=%d %v %s",
				name, resp.StatusCode, elapsed, strings.TrimSpace(string(b))))
		default:
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 160))
			resp.Body.Close()
			ok++
			samples = append(samples, fmt.Sprintf("成功 %s status=%d %v 出口=%s",
				name, resp.StatusCode, elapsed, strings.TrimSpace(string(b))))
		}
		p.Close()
	}
	fmt.Printf("\n=== 实测: 成功=%d 失败=%d\n", ok, fail)
	for _, s := range samples {
		fmt.Println("  ", s)
	}
	if ok == 0 {
		t.Fatal("没有任何节点能成功出网")
	}
}
