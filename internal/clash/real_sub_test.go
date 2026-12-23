package clash

import (
	"fmt"
	"os"
	"sort"
	"testing"
)

// TestParseRealSubscription 用真实订阅内容验证解析（仅在提供文件时运行）。
func TestParseRealSubscription(t *testing.T) {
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

	byType := map[string]int{}
	netw := map[string]int{}
	sup := 0
	var unsup []string
	for _, n := range nodes {
		byType[n.Type]++
		if n.Supported() {
			sup++
			netw[n.Network]++
		} else {
			unsup = append(unsup, fmt.Sprintf("%s [%s] %s", n.Name, n.Type, n.Unsupported))
		}
	}
	fmt.Printf("\n总节点=%d 可用=%d 不可用=%d\n", len(nodes), sup, len(unsup))

	fmt.Println("--- 协议分布")
	keys := []string{}
	for k := range byType {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Printf("  %-12s %d\n", k, byType[k])
	}

	fmt.Println("--- 可用节点传输层")
	nk := []string{}
	for k := range netw {
		nk = append(nk, k)
	}
	sort.Strings(nk)
	for _, k := range nk {
		fmt.Printf("  %-8s %d\n", k, netw[k])
	}

	if len(unsup) > 0 {
		fmt.Println("--- 不可用样例(前 12)")
		for i, s := range unsup {
			if i >= 12 {
				break
			}
			fmt.Println("  ", s)
		}
	}

	fmt.Println("--- 可用节点样例(前 6，凭据已隐去)")
	c := 0
	for _, n := range nodes {
		if !n.Supported() {
			continue
		}
		uuid := n.UUID
		if len(uuid) > 8 {
			uuid = uuid[:8] + "…"
		}
		fmt.Printf("  %s | cipher=%q sec=%q uuid=%s sni=%q ws=%q tls=%v port=%d\n",
			n.Summary(), n.Cipher, n.Security, uuid, n.SNI, n.WSPath, n.TLS, n.Port)
		c++
		if c >= 6 {
			break
		}
	}

	// 关键断言：真实订阅必须能解析出可用节点。
	if sup == 0 {
		t.Fatalf("真实订阅解析出 0 个可用节点")
	}
}
