package indexerstats

import "testing"

func verifiedTitleEvidence() Evidence {
	return Evidence{
		Discrepancy: DiscrepancyTitle, Source: VerificationContentIdentity,
		ProvenanceIntact: true, AdvertisedKnown: true, DeliveredDetected: true,
		Different: true, DefectCausedOutcome: true,
	}
}

func TestEvidenceConfirmation(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Evidence)
		want   bool
	}{
		{"verified title", func(*Evidence) {}, true},
		{"verified quality", func(e *Evidence) {
			e.Discrepancy, e.Source = DiscrepancyQuality, VerificationContentQuality
		}, true},
		{"missing provenance", func(e *Evidence) { e.ProvenanceIntact = false }, false},
		{"unknown claim", func(e *Evidence) { e.AdvertisedKnown = false }, false},
		{"undetected content", func(e *Evidence) { e.DeliveredDetected = false }, false},
		{"no discrepancy", func(e *Evidence) { e.Different = false }, false},
		{"unrelated discrepancy", func(e *Evidence) { e.DefectCausedOutcome = false }, false},
		{"assumed", func(e *Evidence) { e.Assumed = true }, false},
		{"manual override", func(e *Evidence) { e.ManualOverride = true }, false},
		{"wrong verifier", func(e *Evidence) { e.Source = VerificationContentQuality }, false},
		{"parser", func(e *Evidence) { e.Source = "filename_parser" }, false},
		{"unknown discrepancy", func(e *Evidence) { e.Discrepancy = "other" }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := verifiedTitleEvidence()
			tt.change(&e)
			if got := e.Confirmed(); got != tt.want {
				t.Fatalf("Confirmed() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestClassifyResponsibility(t *testing.T) {
	e := verifiedTitleEvidence()
	tests := []struct {
		outcome ImportOutcome
		neutral Responsibility
		e       Evidence
		want    Responsibility
	}{
		{ImportFailed, ResponsibilityUnknown, e, ResponsibilityIndexer},
		{ImportPartial, ResponsibilityUnknown, e, ResponsibilityIndexer},
		{ImportFailed, ResponsibilityApplication, e, ResponsibilityApplication},
		{ImportFailed, ResponsibilityPolicy, e, ResponsibilityPolicy},
		{ImportFailed, ResponsibilityUnknown, Evidence{}, ResponsibilityUnknown},
		{ImportFailed, ResponsibilityIndexer, Evidence{}, ResponsibilityUnknown},
		{ImportSuccess, ResponsibilityUnknown, e, ResponsibilityNone},
		{ImportPending, ResponsibilityUnknown, e, ResponsibilityUnknown},
		{ImportReview, ResponsibilityUnknown, e, ResponsibilityUnknown},
	}
	for _, tt := range tests {
		got := ClassifyResponsibility(tt.outcome, tt.neutral, tt.e)
		if got != tt.want {
			t.Errorf("ClassifyResponsibility(%q, %q) = %q, want %q", tt.outcome, tt.neutral, got, tt.want)
		}
	}
}

func TestAttributableImportReliability(t *testing.T) {
	var counts ImportCounts
	counts.Add(ImportFailed, ResponsibilityApplication, Evidence{})
	counts.Add(ImportFailed, ResponsibilityPolicy, Evidence{})
	counts.Add(ImportFailed, ResponsibilityUnknown, Evidence{})
	counts.Add(ImportPartial, ResponsibilityUnknown, Evidence{})
	counts.Add(ImportPending, ResponsibilityUnknown, Evidence{})
	counts.Add(ImportReview, ResponsibilityUnknown, Evidence{})
	if rate, numerator, denominator := counts.Reliability(); rate != nil || numerator != 0 || denominator != 0 {
		t.Fatalf("neutral-only rate = %v, %d/%d; want nil, 0/0", rate, numerator, denominator)
	}
	counts.Add(ImportSuccess, ResponsibilityNone, Evidence{})
	counts.Add(ImportFailed, ResponsibilityUnknown, verifiedTitleEvidence())
	counts.Add(ImportPartial, ResponsibilityUnknown, verifiedTitleEvidence())
	rate, numerator, denominator := counts.Reliability()
	if rate == nil || *rate != 1.0/3.0 || numerator != 1 || denominator != 3 {
		t.Fatalf("rate = %v, %d/%d; want 1/3", rate, numerator, denominator)
	}
	if counts.Neutral != 4 || counts.Partial != 2 || counts.Pending != 1 || counts.Review != 1 {
		t.Fatalf("unexpected operational counts: %+v", counts)
	}
}
