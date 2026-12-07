package traffic

import (
	"context"
	"testing"
	"time"
)

func TestCountAnnualStats(t *testing.T) {
	dir := t.TempDir()
	tr, err := Open(dir, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Open traffic: %v", err)
	}
	defer tr.Close()

	inYear := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC).Unix()
	prevYear := time.Date(2025, 12, 31, 23, 59, 0, 0, time.UTC).Unix()
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
	end := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC).Unix()

	if _, err := tr.DB().Exec(`INSERT INTO exchanges(id,ts,host,method,url_template,url,status,content_type,req_len,resp_len,path)
VALUES ('ex-1', ?, 'example.com', 'GET', '/', 'http://example.com/', 200, 'text/html', 10, 20, ''),
       ('ex-2', ?, 'example.com', 'GET', '/old', 'http://example.com/old', 200, 'text/html', 10, 20, '')`, inYear, prevYear); err != nil {
		t.Fatalf("insert exchanges: %v", err)
	}
	if _, err := tr.DB().Exec(`INSERT INTO net_flows(id,ts,protocol,dst_ip,dst_port)
VALUES ('nf-1', ?, 'tcp', '1.1.1.1', 443), ('nf-2', ?, 'tcp', '1.1.1.1', 80)`, inYear, inYear); err != nil {
		t.Fatalf("insert net_flows: %v", err)
	}
	if _, err := tr.DB().Exec(`INSERT INTO dns_queries(id,ts,qname)
VALUES ('dns-1', ?, 'example.com')`, inYear); err != nil {
		t.Fatalf("insert dns_queries: %v", err)
	}

	httpCnt, nfCnt, dnsCnt, ok := tr.CountAnnualStats(context.Background(), start, end)
	if !ok {
		t.Fatalf("CountAnnualStats ok = false, want true")
	}
	if httpCnt != 1 || nfCnt != 2 || dnsCnt != 1 {
		t.Fatalf("CountAnnualStats = (%d, %d, %d), want (1, 2, 1)", httpCnt, nfCnt, dnsCnt)
	}

	// Canceled context must degrade cleanly with ok=false.
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, _, ok := tr.CountAnnualStats(canceled, start, end); ok {
		t.Fatalf("expected ok=false on canceled context")
	}
}
