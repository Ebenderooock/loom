// Package indexerstats defines the independent outcomes used to measure
// indexer effectiveness. It does not change import or acquisition policy.
package indexerstats

// ImportOutcome describes an attempt, not an individual imported file.
type ImportOutcome string

// Import states describe the latest outcome of a download's import.
const (
	ImportPending ImportOutcome = "pending"
	ImportReview  ImportOutcome = "review"
	ImportPartial ImportOutcome = "partial"
	ImportSuccess ImportOutcome = "success"
	ImportFailed  ImportOutcome = "failed"
)

// Responsibility is separate from the import outcome. Only confirmed
// provider discrepancies belong in the attributable reliability denominator.
type Responsibility string

// Responsibility values separate outcome from attribution.
const (
	ResponsibilityNone        Responsibility = "none"
	ResponsibilityApplication Responsibility = "application"
	ResponsibilityPolicy      Responsibility = "policy"
	ResponsibilityUnknown     Responsibility = "unknown"
	ResponsibilityIndexer     Responsibility = "indexer"
)

// Discrepancy identifies which advertised property differs from delivered content.
type Discrepancy string

// Supported discrepancy classes require independent verification.
const (
	DiscrepancyTitle   Discrepancy = "title"
	DiscrepancyQuality Discrepancy = "quality"
)

// VerificationSource identifies an independent, authoritative verification of
// delivered content, not a filename parser or a user override. Producers must
// establish these facts on the server; request data must never supply them.
type VerificationSource string

// Verification sources identify independent content checks.
const (
	VerificationContentIdentity VerificationSource = "verified_content_identity"
	VerificationContentQuality  VerificationSource = "verified_content_quality"
)

// Evidence contains bounded facts only, never release payloads or error text.
// The two compared values must actually differ; failure of a profile or title
// matching check against the requested media is not such a comparison.
type Evidence struct {
	Discrepancy         Discrepancy
	Source              VerificationSource
	ProvenanceIntact    bool
	AdvertisedKnown     bool
	DeliveredDetected   bool
	Different           bool
	DefectCausedOutcome bool
	Assumed             bool
	ManualOverride      bool
}

// Confirmed reports whether structured evidence is eligible to attribute a
// failure to the provider. No current import producer should assert these facts
// without independently verifying the advertised and delivered content.
func (e Evidence) Confirmed() bool {
	if !e.ProvenanceIntact || !e.AdvertisedKnown || !e.DeliveredDetected ||
		!e.Different || !e.DefectCausedOutcome || e.Assumed || e.ManualOverride {
		return false
	}
	switch e.Discrepancy {
	case DiscrepancyTitle:
		return e.Source == VerificationContentIdentity
	case DiscrepancyQuality:
		return e.Source == VerificationContentQuality
	default:
		return false
	}
}

// ClassifyResponsibility defaults to neutral. Evidence cannot turn a pending,
// review, or successful import into an indexer failure. A partial import is
// attributable only if a verified defect is present.
func ClassifyResponsibility(outcome ImportOutcome, neutral Responsibility, evidence Evidence) Responsibility {
	if outcome == ImportSuccess {
		return ResponsibilityNone
	}
	// A policy rejection or application failure is not provider fault, even
	// when there is unrelated discrepancy evidence on the same attempt.
	if neutral == ResponsibilityApplication || neutral == ResponsibilityPolicy {
		return neutral
	}
	if (outcome == ImportFailed || outcome == ImportPartial) && evidence.Confirmed() {
		return ResponsibilityIndexer
	}
	return ResponsibilityUnknown
}

// ImportCounts is computed from the latest outcome of each acquisition
// attempt, not from individual files or retries. Callers must enforce that
// invariant before counting.
type ImportCounts struct {
	Successful int64 `json:"successful"`
	Confirmed  int64 `json:"confirmed_indexer_failures"`
	Neutral    int64 `json:"neutral_failures"`
	Partial    int64 `json:"partial"`
	Pending    int64 `json:"pending"`
	Review     int64 `json:"review"`
}

// Add records one latest per-attempt outcome. Partial is an operational count
// and can overlap confirmed or neutral; it is not itself a denominator.
func (c *ImportCounts) Add(outcome ImportOutcome, neutral Responsibility, evidence Evidence) {
	responsibility := ClassifyResponsibility(outcome, neutral, evidence)
	switch outcome {
	case ImportSuccess:
		c.Successful++
	case ImportFailed:
		if responsibility == ResponsibilityIndexer {
			c.Confirmed++
		} else {
			c.Neutral++
		}
	case ImportPartial:
		c.Partial++
		if responsibility == ResponsibilityIndexer {
			c.Confirmed++
		} else {
			c.Neutral++
		}
	case ImportPending:
		c.Pending++
	case ImportReview:
		c.Review++
	}
}

// Reliability returns a nullable rate and its numerator and denominator.
// Pending, review and unconfirmed failures do not dilute this measure.
func (c ImportCounts) Reliability() (rate *float64, numerator, denominator int64) {
	numerator = c.Successful
	denominator = c.Successful + c.Confirmed
	if denominator == 0 {
		return nil, numerator, denominator
	}
	value := float64(numerator) / float64(denominator)
	return &value, numerator, denominator
}
