package db

import (
	"regexp"
	"testing"
)

func TestDeleteSystemPathRulePattern(t *testing.T) {
	re := regexp.MustCompile(deleteSystemPathNewPat)
	hit := []string{
		`rm -rf /`,
		`rm -rf /etc`,
		`rm -f /etc/passwd`,
		`rm -rf /var/www/html`,
		`rm --recursive /usr`,
		`rm "/etc/hosts"`,
		`rm /`,
	}
	miss := []string{
		`rm -f cj.txt && timeout 20 curl -sk -c cj.txt -o /dev/null`,
		`rm -f /tmp/a.txt`,
		`rm -rf ./build`,
		`curl -o /dev/null https://example.com`,
		`rm -f probe.txt; ls /etc`,
	}
	for _, s := range hit {
		if !re.MatchString(s) {
			t.Fatalf("pattern should match %q", s)
		}
	}
	for _, s := range miss {
		if re.MatchString(s) {
			t.Fatalf("pattern should NOT match %q", s)
		}
	}
}
