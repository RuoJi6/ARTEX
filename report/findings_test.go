package report

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Autumn-27/artex/db"
)

func TestFindingFilenameFormat(t *testing.T) {
	got := FindingFilename(&db.DBFinding{
		ID:       13,
		Severity: "high",
		Name:     "JeecgBoot 3.9.6 图片抓取SSRF漏洞",
	})
	want := "high_#13_JeecgBoot_3.9.6_图片抓取SSRF漏洞.md"
	if got != want {
		t.Fatalf("FindingFilename() = %q, want %q", got, want)
	}

	gotCase := FindingFilename(&db.DBFinding{
		ID:           13,
		ExportCaseID: 12,
		Severity:     "high",
		Name:         "JeecgBoot 3.9.6 图片抓取SSRF漏洞",
	})
	wantCase := "high_case12_JeecgBoot_3.9.6_图片抓取SSRF漏洞.md"
	if gotCase != wantCase {
		t.Fatalf("FindingFilename(case) = %q, want %q", gotCase, wantCase)
	}
}

func TestFindingFilenameValidUTF8AndZipFlag(t *testing.T) {
	cases := []struct {
		name       string
		wantPrefix string
		finding    *db.DBFinding
	}{
		{
			name:       "long chinese title offset 0",
			wantPrefix: "high_#101_",
			finding: &db.DBFinding{
				ID:       101,
				Severity: "high",
				Name:     strings.Repeat("漏洞", 30),
			},
		},
		{
			name:       "long chinese title offset 1",
			wantPrefix: "critical_#102_",
			finding: &db.DBFinding{
				ID:       102,
				Severity: "critical",
				Name:     "a" + strings.Repeat("注入", 30),
			},
		},
		{
			name:       "long chinese title offset 2",
			wantPrefix: "medium_#103_",
			finding: &db.DBFinding{
				ID:       103,
				Severity: "medium",
				Name:     "ab" + strings.Repeat("越权", 30),
			},
		},
		{
			name:       "long consolidated case chinese title",
			wantPrefix: "high_case12_",
			finding: &db.DBFinding{
				ID:           104,
				ExportCaseID: 12,
				Severity:     "high",
				Name:         "后台管理接口未授权访问与任意文件读取漏洞" + strings.Repeat("详细描述", 15),
			},
		},
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	wantNames := make([]string, 0, len(cases))

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := FindingFilename(tc.finding)
			if !strings.HasPrefix(got, tc.wantPrefix) {
				t.Fatalf("expected prefix %q, got %q", tc.wantPrefix, got)
			}
			if !strings.HasSuffix(got, ".md") {
				t.Fatalf("expected .md suffix, got %q", got)
			}
			stem := strings.TrimSuffix(got, ".md")
			if len(stem) > 120 {
				t.Fatalf("expected stem <= 120 bytes, got %d (%q)", len(stem), got)
			}
			if !utf8.ValidString(got) {
				t.Fatalf("expected valid UTF-8 filename, got invalid bytes %x", []byte(got))
			}
			if strings.ContainsRune(got, utf8.RuneError) {
				t.Fatalf("unexpected UTF-8 replacement rune in %q", got)
			}

			w, err := zw.Create(got)
			if err != nil {
				t.Fatalf("zip.Create(%q): %v", got, err)
			}
			if _, err := w.Write([]byte("# test\n")); err != nil {
				t.Fatalf("zip write: %v", err)
			}
			wantNames = append(wantNames, got)
		})
	}

	if err := zw.Close(); err != nil {
		t.Fatalf("zip.Close: %v", err)
	}

	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	if len(zr.File) != len(wantNames) {
		t.Fatalf("expected %d zip entries, got %d", len(wantNames), len(zr.File))
	}
	for i, f := range zr.File {
		if f.Name != wantNames[i] {
			t.Errorf("entry %d name = %q, want %q", i, f.Name, wantNames[i])
		}
		if f.NonUTF8 || f.Flags&0x800 == 0 {
			t.Errorf("entry %d (%q) missing ZIP UTF-8 flag (NonUTF8=%v, Flags=0x%x)", i, f.Name, f.NonUTF8, f.Flags)
		}
	}
}
