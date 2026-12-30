package server

import (
	"strings"
	"testing"
	"time"
)

// TestRedactSubscriptionURL 确认订阅链接（含 token）不会落进错误信息与日志。
func TestRedactSubscriptionURL(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "普通 url.Error",
			in:   `Get "https://sub.example.com/link?token=SECRET123": dial tcp: i/o timeout`,
			want: `Get "<订阅链接已隐去>": dial tcp: i/o timeout`,
		},
		{
			name: "http 链接",
			in:   "拉取订阅失败: http://sub.example.com/a?token=abc",
			want: "拉取订阅失败: <订阅链接已隐去>",
		},
		{
			name: "多个链接",
			in:   "https://a.example.com/?t=1 and https://b.example.com/?t=2",
			want: "<订阅链接已隐去> and <订阅链接已隐去>",
		},
		{
			name: "无链接",
			in:   "订阅内容为空",
			want: "订阅内容为空",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := redactSubscriptionURL(tc.in)
			if got != tc.want {
				t.Fatalf("脱敏结果不符:\n得到 %q\n期望 %q", got, tc.want)
			}
			if strings.Contains(got, "SECRET") || strings.Contains(got, "token=") {
				t.Fatalf("脱敏后仍泄露 token: %q", got)
			}
		})
	}
}

// TestRedactSubscriptionURLTerminates 防止替换标记再次命中导致死循环。
func TestRedactSubscriptionURLTerminates(t *testing.T) {
	done := make(chan string, 1)
	go func() {
		// 这个输入会让旧实现在同一位置反复命中。
		done <- redactSubscriptionURL("https://x.example.com")
	}()
	select {
	case got := <-done:
		if got != "<订阅链接已隐去>" {
			t.Fatalf("得到 %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("redactSubscriptionURL 死循环")
	}
}

// TestMaskSubscriptionURL 确认接口回显的订阅链接不带 token。
func TestMaskSubscriptionURL(t *testing.T) {
	got := maskSubscriptionURL("https://user:pass@sub.example.com/link?token=SECRET#frag")
	if strings.Contains(got, "SECRET") || strings.Contains(got, "pass") || strings.Contains(got, "frag") {
		t.Fatalf("回显仍含敏感信息: %q", got)
	}
	if !strings.Contains(got, "sub.example.com") {
		t.Fatalf("回显应保留主机名: %q", got)
	}
}

// TestValidateClashSubscriptionURL 校验订阅链接的准入规则。
func TestValidateClashSubscriptionURL(t *testing.T) {
	if _, err := validateClashSubscriptionURL("ftp://x"); err == nil {
		t.Fatal("非 http(s) 应当被拒绝")
	}
	if _, err := validateClashSubscriptionURL("https://"); err == nil {
		t.Fatal("缺少主机名应当被拒绝")
	}
	if _, err := validateClashSubscriptionURL("  "); err != nil {
		t.Fatalf("空值应当被允许（表示清空）: %v", err)
	}
	got, err := validateClashSubscriptionURL("  https://sub.example.com/a?token=x  ")
	if err != nil {
		t.Fatalf("合法链接被拒: %v", err)
	}
	if got != "https://sub.example.com/a?token=x" {
		t.Fatalf("应去掉首尾空白，得到 %q", got)
	}
}
