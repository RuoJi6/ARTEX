package db

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
)

// noProgressSignal matches fact details that report an empty or unchanged result.
// It is only one of the inputs to the no-progress decision: recording a streak also
// requires that the round produced no new asset, anchor, or finding.
var noProgressSignal = regexp.MustCompile(`(?i)(无新增|为空|仍缺|没有新材料|unchanged)`)

var detailSpace = regexp.MustCompile(`\s+`)

// ProgressKey derives a wording-independent key for no-progress accounting.
//
// The key is the same structural identity the attack-surface matrix uses
// (asset, normalized entry point, vulnerability class), so two intents that only
// differ in phrasing collapse onto one key while genuinely different attack
// surfaces stay separate. Intent text is deliberately not part of the key.
func ProgressKey(assetID int64, entryPoint, vulnClass string) string {
	entry := NormalizeSurfaceEntryPoint(entryPoint)
	class := strings.ToLower(strings.TrimSpace(vulnClass))
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d|%s|%s", assetID, entry, class)))
	return hex.EncodeToString(sum[:])
}

// DetailSignature normalizes a fact detail so repeated tool output that differs
// only in whitespace or letter case is recognized as the same observation.
func DetailSignature(detail string) string {
	normalized := strings.ToLower(detailSpace.ReplaceAllString(strings.TrimSpace(detail), " "))
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:])
}

// ReportsNoProgress reports whether a fact detail describes an empty result.
// A verdict of inconclusive is NOT progress-neutral: "no conclusion" differs from
// "no output", so callers must exclude it before counting a streak.
func ReportsNoProgress(detail string) bool {
	return noProgressSignal.MatchString(detail)
}

// NoProgressCounts reports whether this fact may extend a no-progress streak.
// Human-authored intents and inconclusive verdicts are exempt, so a pending
// verification or an operator's own step never trips the breaker.
func NoProgressCounts(origin, verdict, detail string) bool {
	if origin == "human" {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(verdict), "inconclusive") {
		return false
	}
	return ReportsNoProgress(detail)
}
