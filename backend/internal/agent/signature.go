package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
)

// Signature fingerprints the confirmed data an investigation looked at: the finding, its purchase's totals
// and the confirmed values of the purchase's documents. When the data now has a different signature, the
// investigation describes records that have since changed, and is shown as out of date.
//
// It deliberately leaves out what people do about the finding (its status, notes and decisions): those do
// not change what the documents say, so they must not make an investigation look stale. It is a function
// of exactly what the agent's tools can show, so it can only change when the agent would see something new.
func Signature(f FindingInfo, p PurchaseInfo, docs []DocumentInfo) string {
	f.Status = ""
	sorted := append([]DocumentInfo(nil), docs...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	b, err := json.Marshal(struct {
		Finding  FindingInfo
		Purchase PurchaseInfo
		Docs     []DocumentInfo
	}{f, p, sorted})
	if err != nil {
		// Plain structs of strings and numbers cannot fail to encode; an empty signature is refused by the
		// database, so a failure here can never be stored as a valid one.
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
