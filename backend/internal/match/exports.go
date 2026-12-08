package match

// Small exports so reconciliation uses exactly the same notion of "the same material", "the
// same unit" and "the same reference" as matching does. Two stages that disagreed about
// that would give answers that contradict each other on one screen.

// MaterialThreshold is the similarity at which two descriptions count as one material.
const MaterialThreshold = materialThreshold

// MaterialSimilarity is how alike two material descriptions are, from 0 to 1.
func MaterialSimilarity(a, b string) float64 { return materialSimilarity(a, b) }

// SameUnit reports whether two units count the same thing ("lengths" and "pcs" do; "rolls"
// and "lengths" do not). Two empty units are the same: nothing says they differ.
func SameUnit(a, b string) bool { return unitFamily(a) == unitFamily(b) }

// NormRef reduces a document number to letters and digits, upper case.
func NormRef(s string) string { return normRef(s) }
