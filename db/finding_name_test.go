package db

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestNormalizeFindingName(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "empty and whitespace only",
			in:   "  \n\t  ",
			want: "",
		},
		{
			name: "collapse newlines and spaces",
			in:   "  JeecgBoot 3.9.6\n  图片抓取\t\tSSRF漏洞  ",
			want: "JeecgBoot 3.9.6 图片抓取 SSRF漏洞",
		},
		{
			name: "exact 60 runes preserved",
			in:   strings.Repeat("漏", MaxFindingNameRunes),
			want: strings.Repeat("漏", MaxFindingNameRunes),
		},
		{
			name: "truncate long chinese title by rune boundary",
			in:   strings.Repeat("漏洞", 40),
			want: strings.Repeat("漏洞", 30),
		},
		{
			name: "truncate mixed ascii and chinese",
			in:   "JeecgBoot 3.9.6 Pro " + strings.Repeat("图形报表SQL注入漏洞", 6),
			want: string([]rune("JeecgBoot 3.9.6 Pro " + strings.Repeat("图形报表SQL注入漏洞", 6))[:MaxFindingNameRunes]),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := NormalizeFindingName(tc.in)
			if got != tc.want {
				t.Fatalf("NormalizeFindingName(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if !utf8.ValidString(got) {
				t.Fatalf("result is not valid UTF-8: %x", []byte(got))
			}
			if utf8.RuneCountInString(got) > MaxFindingNameRunes {
				t.Fatalf("rune count %d exceeds %d", utf8.RuneCountInString(got), MaxFindingNameRunes)
			}
		})
	}
}
