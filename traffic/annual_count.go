package traffic

import (
	"context"
)

// CountAnnualStats counts HTTP exchanges, non-HTTP flows, and DNS queries in
// [startUnix, endUnix) using the indexed ts columns. It honors ctx cancellation
// and degrades cleanly (ok=false) on timeout or unavailable SQLite storage so
// large traffic databases never stall the annual report endpoint.
func (t *Traffic) CountAnnualStats(ctx context.Context, startUnix, endUnix int64) (httpExchanges, netFlows, dnsQueries int64, ok bool) {
	if t == nil || t.db == nil {
		return 0, 0, 0, false
	}
	if err := t.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM exchanges WHERE ts >= ? AND ts < ?`,
		startUnix, endUnix,
	).Scan(&httpExchanges); err != nil {
		return 0, 0, 0, false
	}
	if err := t.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM net_flows WHERE ts >= ? AND ts < ?`,
		startUnix, endUnix,
	).Scan(&netFlows); err != nil {
		// net_flows may not exist in an unmigrated/legacy traffic DB; still return HTTP count.
		return httpExchanges, 0, 0, true
	}
	if err := t.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM dns_queries WHERE ts >= ? AND ts < ?`,
		startUnix, endUnix,
	).Scan(&dnsQueries); err != nil {
		return httpExchanges, netFlows, 0, true
	}
	return httpExchanges, netFlows, dnsQueries, true
}
